package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
)

// Format is the roster format this kakel writes.
//
// A format only goes up, and a kakel takes a roster of a higher format
// than its own as long as the fields it knows still check: it keeps the
// fields it does not know and signs them on into the next version (see
// Unknown). So a format bump never locks an older kakel out. A change
// that older kakels must refuse cannot be made by a new field; it needs
// a new signing domain, which they will not verify.
const Format = 1

// MaxRevision caps record revisions, roster versions and head numbers,
// far below what a uint64 holds, so nobody can push one to the top and
// leave no room above it. It is also the largest whole number a
// float64 holds exactly, so other JSON readers see the same number.
const MaxRevision = 1 << 53

// Roster errors. Each says why a version was refused.
var (
	ErrOtherNetwork = errors.New("network: the roster is for another network")
	ErrRosterOld    = errors.New("network: the roster is not newer than the one held")
	ErrRosterGap    = errors.New("network: the roster skips a version")
	ErrRosterFork   = errors.New("network: the roster does not follow the one held")
	ErrNotAdmin     = errors.New("network: the roster is not signed by an admin of the version before")
	ErrUntrusted    = errors.New("network: the roster is not the one the invite or code names")
	ErrNoRecovery   = errors.New("network: only the recovery code may change the recovery keys")
	ErrEpochBack    = errors.New("network: the roster goes back to an older data key")
	ErrKeyChanged   = errors.New("network: the roster changes the data key without a new epoch")
	ErrCodeReplaced = errors.New("network: this recovery code was replaced; use the newest one")
	ErrRoleChanged  = errors.New("network: a device's role cannot change; remove it first, then add it again")
	ErrDropsCode    = errors.New("network: the fork would drop a version the recovery code signed")
	ErrDoorChanged  = errors.New("network: the roster changes the network's door key, which never changes")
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
	// ID is DeviceID(DeviceKey).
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
	// Admin is the admin key an admin device holds, one of the roster's
	// Admins, so removing the device takes its key off with it (Drop).
	// It is empty for a server, and for a device whose admin key the
	// roster never tied to it.
	Admin ed25519.PublicKey `json:"admin,omitempty"`
	// Unknown holds the fields a newer kakel wrote that this one does
	// not know, kept as they came and signed on into the next version.
	Unknown jsontext.Value `json:",embed"`
}

// DeviceID is the ID a device with the device key pub has: hex of the
// first 16 bytes of its SHA-256. A roster takes no other, so a new
// device cannot take an old one's ID, and a device cannot change its
// key and keep its ID.
func DeviceID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:idLen])
}

// IDPrefix is the part of a device's ID that starts the ID of each of
// its own records (see NewOwnID). No two devices in a roster share it.
func IDPrefix(device string) string { return device[:min(len(device), idLen)] }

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
	// WireGuard is the relay's WireGuard key and port, set in a roster
	// version of its own as soon as an admin kakel sees the relay's
	// wireguard door answer, before any phone or address needs it. Nil
	// for a relay that runs no WireGuard (as far as the roster says).
	WireGuard *RelayWG `json:"wireguard,omitzero"`
	// Hub, when not nil, says the relay takes kakels over QUIC on one
	// UDP port, WireGuard's too, behind the roster's DoorKey (see
	// network/hub.go). Address then names it: for a relay that had one
	// before, the TCP address it had; for a new hub, a made-up name
	// nothing dials (HubAddress).
	Hub *Hub `json:"hub,omitzero"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`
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
	// Admins are the keys that may sign the next version, beside the
	// recovery key.
	Admins []ed25519.PublicKey `json:"admins"`
	// RecoveryKey is the admin key the recovery code derives. It may
	// sign the next version like an admin key, and more: only a version
	// it signs may change it or RecoveryBoxKey, and a version it signs
	// beats another at the same height (see Fork).
	RecoveryKey ed25519.PublicKey `json:"recoveryKey"`
	// RecoveryBoxKey is the box key the recovery code derives, so the
	// data key can be wrapped for it at every epoch.
	RecoveryBoxKey []byte `json:"recoveryBoxKey"`
	// Epoch numbers the data key records are sealed with now. It goes up
	// by at least one when the key changes, and never down.
	Epoch uint64 `json:"epoch"`
	// KeyCheck is the epoch's data key's check value (DataKey.Check).
	// A kakel takes a data key handed to it only when it matches, so
	// nobody but an admin can choose the key it seals with.
	KeyCheck []byte  `json:"keyCheck"`
	Relays   []Relay `json:"relays"`
	// Phones are the phones on the network (network/phones.go). Every
	// relay in WireGuardRelays takes every phone.
	Phones []Phone `json:"phones,omitempty"`
	// PhoneAddrs are the addresses the phones open, and where each goes.
	PhoneAddrs []PhoneAddr `json:"phoneAddrs,omitempty"`
	// PhoneNames turns on the name server at 10.98.99.1 in the tunnel.
	PhoneNames bool `json:"phoneNames,omitzero"`
	// KakelHubs are the hubs ever given an address for kakel on the
	// phones (phonekakel.go), ticked or not. They are here and not on
	// each Relay: an older kakel takes any change of a hub's entry for a
	// new hub, and its hub would keep the version out.
	KakelHubs []KakelHub `json:"kakelHubs,omitempty"`
	// DoorKey is the network's door key: the DoorKeySize bytes each datagram to
	// a hub is tagged with (relay/hubdoor.go). It comes with the first
	// hub, and never changes after, so a kakel that was away can always
	// knock.
	DoorKey []byte `json:"doorKey,omitempty"`
	// Secrets says who may open the synced secrets (network/secrets.go), nil
	// while nobody syncs any.
	Secrets *Secrets `json:"secrets,omitzero"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`

	hash []byte
}

// SignedRoster is a roster version as it travels and is stored: its
// bytes exactly as signed, the admin key that signed them, and the
// signature.
type SignedRoster struct {
	Data   []byte            `json:"data"`
	Signer ed25519.PublicKey `json:"signer"`
	Sig    []byte            `json:"sig"`
	// Yes is the word of the hub this version takes off, made once it took
	// the version, so it isn't among the bytes signed (hubchange.go). Two
	// versions are the same when their Data is.
	Yes *HubYes `json:"hubYes,omitzero"`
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

// IsAdminKey reports whether pub may sign the next version: one of the
// admin keys, or the recovery key.
func (r *Roster) IsAdminKey(pub ed25519.PublicKey) bool {
	return r.IsRecoveryKey(pub) || slices.ContainsFunc(r.Admins, func(a ed25519.PublicKey) bool {
		return bytes.Equal(a, pub)
	})
}

// IsRecoveryKey reports whether pub is the recovery code's admin key.
func (r *Roster) IsRecoveryKey(pub ed25519.PublicKey) bool {
	return len(pub) == ed25519.PublicKeySize && bytes.Equal(r.RecoveryKey, pub)
}

// isAdminDevice reports whether the device id is in the roster with the
// admin role.
func (r *Roster) isAdminDevice(id string) bool {
	d, ok := r.Device(id)
	return ok && d.Role == RoleAdmin
}

// Next returns a copy of r to edit into the version after it. Fields
// this kakel does not know go along untouched.
func (r *Roster) Next() Roster {
	n := Roster{
		Format:         max(r.Format, Format),
		Network:        r.Network,
		Version:        r.Version + 1,
		Prev:           r.Hash(),
		RecoveryKey:    slices.Clone(r.RecoveryKey),
		RecoveryBoxKey: slices.Clone(r.RecoveryBoxKey),
		Epoch:          r.Epoch,
		KeyCheck:       slices.Clone(r.KeyCheck),
		DoorKey:        slices.Clone(r.DoorKey),
		Secrets:        r.Secrets.clone(),
		Unknown:        slices.Clone(r.Unknown),
	}
	for _, d := range r.Devices {
		d.DeviceKey = slices.Clone(d.DeviceKey)
		d.HostKey = slices.Clone(d.HostKey)
		d.BoxKey = slices.Clone(d.BoxKey)
		d.Admin = slices.Clone(d.Admin)
		d.Unknown = slices.Clone(d.Unknown)
		n.Devices = append(n.Devices, d)
	}
	for _, rl := range r.Relays {
		rl.Pin = slices.Clone(rl.Pin)
		rl.WireGuard = cloneWG(rl.WireGuard)
		rl.Hub = rl.Hub.clone()
		rl.Unknown = slices.Clone(rl.Unknown)
		n.Relays = append(n.Relays, rl)
	}
	for _, a := range r.Admins {
		n.Admins = append(n.Admins, slices.Clone(a))
	}
	r.clonePhones(&n)
	return n
}

// clone is a copy of r that shares nothing with it.
func (r *Roster) clone() *Roster {
	n := r.Next()
	n.Format, n.Version, n.Prev, n.hash = r.Format, r.Version, slices.Clone(r.Prev), slices.Clone(r.hash)
	return &n
}

// clone is a copy of s that shares nothing with it.
func (s SignedRoster) clone() SignedRoster {
	c := SignedRoster{Data: slices.Clone(s.Data), Signer: slices.Clone(s.Signer), Sig: slices.Clone(s.Sig)}
	if s.Yes != nil {
		c.Yes = &HubYes{Cert: slices.Clone(s.Yes.Cert), Sig: slices.Clone(s.Yes.Sig)}
	}
	return c
}

// Drop takes the device id off r, a roster being edited, and its admin
// key off the admins with it. It returns the device, and false when r
// does not list it. Sign the result with a key that stays an admin key:
// the device's own, being dropped, is not one any more.
//
// A device whose admin key the roster never tied to it (Device.Admin)
// keeps that key among the admins: the key is only known by the device
// it was made on. Replace it from that kakel, or with the recovery code.
func (r *Roster) Drop(id string) (Device, bool) {
	i := slices.IndexFunc(r.Devices, func(d Device) bool { return d.ID == id })
	if i < 0 {
		return Device{}, false
	}
	d := r.Devices[i]
	r.Devices = slices.Delete(slices.Clone(r.Devices), i, i+1)
	if len(d.Admin) > 0 {
		r.Admins = slices.DeleteFunc(slices.Clone(r.Admins), func(a ed25519.PublicKey) bool { return bytes.Equal(a, d.Admin) })
	}
	return d, true
}

// AdminDevices counts the devices in r with the admin role.
func (r *Roster) AdminDevices() int {
	n := 0
	for _, d := range r.Devices {
		if d.Role == RoleAdmin {
			n++
		}
	}
	return n
}

// Sign signs a roster version with an admin key, and returns it signed
// and as read back, with its Hash set. It checks the roster is well
// formed, not that the key may sign it: that is Verify's job, on every
// kakel that receives it.
//
// Signing version 1 is how a network is made, and the roster Sign hands
// back is the first one its maker trusts.
//
// It tidies what kakel on the phone holds first (tidyKakel), so a computer
// or a hub that leaves takes what names it along, whichever way it left.
func Sign(r Roster, admin ed25519.PrivateKey) (SignedRoster, *Roster, error) {
	r.Format = max(r.Format, Format)
	r.tidyKakel()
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

// Verify accepts next as the version after cur.
//
// It must be for the same network, exactly one up, name cur's hash as
// Prev, and be signed by one of cur's admin keys or its recovery key.
// The epoch may not go down, and the data key's check may change only
// with the epoch. Only a version the recovery key signed may change the
// recovery keys, so an admin key alone, a thief's say, cannot take the
// network's way back away. A device keeps its role for as long as it
// is in the roster: to demote one, remove it and add it again with new
// keys, so its records go through TakeOver.
//
// cur may not be nil: a kakel's first roster comes from Trust (an
// invite), Recover (the recovery code) or Sign (making the network),
// never from a version that merely signs itself.
func Verify(cur *Roster, next SignedRoster) (*Roster, error) {
	if cur == nil || len(cur.hash) == 0 {
		return nil, ErrUntrusted
	}
	r, err := next.open()
	if err != nil {
		return nil, err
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
	case r.Epoch < cur.Epoch:
		return nil, ErrEpochBack
	case r.Epoch == cur.Epoch && !bytes.Equal(r.KeyCheck, cur.KeyCheck):
		return nil, ErrKeyChanged
	case (!bytes.Equal(r.RecoveryKey, cur.RecoveryKey) || !bytes.Equal(r.RecoveryBoxKey, cur.RecoveryBoxKey)) &&
		!cur.IsRecoveryKey(next.Signer):
		return nil, ErrNoRecovery
	case len(cur.DoorKey) > 0 && !bytes.Equal(r.DoorKey, cur.DoorKey):
		return nil, ErrDoorChanged
	}
	if err := followsSecrets(cur.Secrets, r.Secrets); err != nil {
		return nil, err
	}
	roles := make(map[string]Role, len(cur.Devices))
	for _, d := range cur.Devices {
		roles[d.ID] = d.Role
	}
	for _, d := range r.Devices {
		if old, ok := roles[d.ID]; ok && old != d.Role {
			return nil, ErrRoleChanged
		}
	}
	return r, nil
}

// Fork settles two versions at one height. held is what a kakel has
// from that height up, in order, and offered another version that
// follows parent. offered wins only when parent's recovery key signed
// it and CheckDrop lets held go; then Fork returns it, and held is to
// be dropped. Otherwise held stays, and Fork says ErrRosterFork or
// ErrDropsCode.
//
// This is how the recovery code takes a network back: from a thief who
// signed a version with a stolen admin key, or from an admin that was
// being removed and signed a version of its own at the same time.
func Fork(parent *Roster, held []SignedRoster, offered SignedRoster) (*Roster, error) {
	if len(held) == 0 {
		return nil, ErrRosterFork
	}
	r, err := Verify(parent, offered)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(held[0].Data, offered.Data) {
		return r, nil
	}
	if !parent.IsRecoveryKey(offered.Signer) {
		return nil, ErrRosterFork
	}
	if err := CheckDrop(parent, held); err != nil {
		return nil, err
	}
	return r, nil
}

// CheckDrop says whether a fork may drop held, the versions after
// parent, in order. It refuses with ErrDropsCode when the recovery key
// of the version before signed any of them, and with ErrRosterFork
// when the first follows parent that way too: a version the recovery
// key signed is never undone.
//
// That is what keeps a replaced code from rolling the network back.
// After v1, v2, v3 (the code replaces itself) and v4, the old code is
// still v1's recovery key, and could sign a v2 that beats the v2 held.
// Dropping v2 would drop v3 with it, which the old code signed, so it
// is refused: no fork reaches below the newest version its parent's
// recovery key signed.
//
// The relay (#347) applies the same rule to the chain it serves, by
// calling CheckDrop before it replaces a version.
//
// The rule protects only a kakel that holds the whole chain. One that
// holds v1 and v2 and never saw v3 can still be handed a v2 signed by
// the old code, by a relay that lies or over another path. So before a
// kakel takes a fork the recovery key signed, it fetches the newest
// version from every relay in the roster and checks against the
// longest chain it gets (#351).
func CheckDrop(parent *Roster, held []SignedRoster) error {
	cur := parent
	for i, s := range held {
		if cur.IsRecoveryKey(s.Signer) {
			if i == 0 {
				return ErrRosterFork
			}
			return ErrDropsCode
		}
		next, err := Verify(cur, s)
		if err != nil {
			return fmt.Errorf("network: roster version after %d: %w", versionOf(cur), err)
		}
		cur = next
	}
	return nil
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
// and it is public, so a roster merely naming it proves nothing: the
// vouch, over that version's hash, does.
//
// What the relay is still trusted for: to hand over the whole chain, up
// to the newest version. Every version in it is checked, so the relay
// cannot add a device or change one, but it can stop the chain short.
// The kakel then recovers onto an older version, and the version it
// signs next is one the other kakels already have at that height.
// Signed by the recovery key, it still wins there (see Fork), unless
// the recovery key signed one of the versions it would drop; then they
// keep theirs and this kakel must fetch the rest of the chain from
// them.
//
// When the chain shows the code was replaced, Recover says
// ErrCodeReplaced.
func Recover(chain []SignedRoster, vouch []byte, code RecoveryCode) (*Roster, error) {
	if len(chain) == 0 {
		return nil, ErrUntrusted
	}
	first, err := chain[0].open()
	if err != nil {
		return nil, err
	}
	admin := code.AdminKey().Public().(ed25519.PublicKey)
	if verify(admin, domainVouch, first.Network, first.hash, vouch) != nil || !first.IsRecoveryKey(admin) {
		return nil, ErrUntrusted
	}
	last, err := Advance(first, chain[1:])
	if err != nil {
		return nil, err
	}
	if !last.IsRecoveryKey(admin) {
		return nil, ErrCodeReplaced
	}
	return last, nil
}

// Version reads a signed roster's version, checking only its shape and
// that its signer signed it, not that the signer may: for sorting what
// a relay hands over before checking it along the chain held.
func (s SignedRoster) Version() (uint64, error) {
	r, err := s.open()
	if err != nil {
		return 0, err
	}
	return r.Version, nil
}

// Open reads a signed roster this kakel kept itself, checking only what Version
// does.
func (s SignedRoster) Open() (*Roster, error) { return s.open() }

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
	if err := decodeStrict(s.Data, &r); err != nil {
		return nil, err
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
	case r.Format < 1:
		return bad("unknown format")
	case !ValidID(r.Network):
		return bad("network ID")
	case r.Version == 0 || r.Version > MaxRevision:
		return bad("version")
	case r.Version == 1 && len(r.Prev) != 0:
		return bad("version 1 names a version before it")
	case r.Version > 1 && len(r.Prev) != sha256.Size:
		return bad("no hash of the version before")
	case len(r.Admins) == 0 && r.Version == 1:
		// Later, the last admin may be removed with the recovery code:
		// then only the recovery key signs the next version.
		return bad("no admin key")
	case len(r.RecoveryKey) != ed25519.PublicKeySize:
		return bad("recovery key")
	case len(r.RecoveryBoxKey) != 32:
		return bad("recovery box key")
	case r.Epoch == 0 || r.Epoch > MaxRevision:
		return bad("epoch")
	case len(r.KeyCheck) != keyCheckSize:
		return bad("data key check")
	}
	for i, a := range r.Admins {
		if len(a) != ed25519.PublicKeySize {
			return bad("admin key")
		}
		if bytes.Equal(a, r.RecoveryKey) {
			return bad("the recovery key is an admin key too")
		}
		for _, b := range r.Admins[:i] {
			if bytes.Equal(a, b) {
				return bad("admin key twice")
			}
		}
	}
	// Looked up, not searched: whoever has an admin key can sign in thousands
	// of computers, and every kakel checks each version of them.
	admins := make(map[string]bool, len(r.Admins))
	for _, a := range r.Admins {
		admins[string(a)] = true
	}
	ids, devices, hosts, boxes := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, d := range r.Devices {
		if err := d.check(); err != nil {
			return err
		}
		if bytes.Equal(d.BoxKey, r.RecoveryBoxKey) {
			return bad("a device has the recovery box key")
		}
		if len(d.Admin) > 0 && !admins[string(d.Admin)] {
			return bad("a device's admin key is not one of the admins")
		}
		// Two IDs that begin alike are one to a certificate.
		id, device, host, box := IDPrefix(d.ID), string(d.DeviceKey), string(d.HostKey), string(d.BoxKey)
		switch {
		case ids[id]:
			return bad("device ID twice")
		case devices[device]:
			return bad("device key twice")
		case hosts[host]:
			return bad("host key twice")
		case boxes[box]:
			return bad("box key twice")
		}
		ids[id], devices[device], hosts[host], boxes[box] = true, true, true, true
	}
	for _, rl := range r.Relays {
		if rl.Address == "" || len(rl.Pin) != sha256.Size {
			return bad("relay")
		}
		if rl.Hub != nil {
			if err := rl.Hub.check(); err != nil {
				return err
			}
			if len(r.DoorKey) == 0 {
				return bad("a hub with no door key")
			}
		}
	}
	if len(r.DoorKey) != 0 && len(r.DoorKey) != DoorKeySize {
		return bad("door key")
	}
	if err := r.Secrets.check(); err != nil {
		return err
	}
	return r.checkPhones()
}

// check reports whether a device is shaped as a roster needs.
func (d Device) check() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	switch {
	case !ValidID(d.ID):
		return bad("device ID")
	case len(d.DeviceKey) == ed25519.PublicKeySize && d.ID != DeviceID(d.DeviceKey):
		return bad("the device ID is not the device key's")
	case d.Role == "" || len(d.Role) > 64:
		return bad("device role")
	case len(d.DeviceKey) != ed25519.PublicKeySize:
		return bad("device key")
	case len(d.HostKey) != ed25519.PublicKeySize:
		return bad("host key")
	case len(d.BoxKey) != 32:
		return bad("box key")
	case len(d.Admin) != 0 && len(d.Admin) != ed25519.PublicKeySize:
		return bad("a device's admin key")
	case len(d.Admin) != 0 && d.Role != RoleAdmin:
		return bad("a device that is not an admin holds an admin key")
	}
	return nil
}
