package network

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/internal/sealbox"
)

// Invite errors.
var (
	ErrInviteExpired = errors.New("network: the invite has expired; make a new one")
	ErrInviteUsed    = errors.New("network: the invite has been used already; make a new one")
	ErrNotInvite     = errors.New("network: that is not an invite")
	ErrNewerInvite   = errors.New("network: the invite needs a newer kakel")
	ErrRole          = errors.New("network: a device joins as an admin or a server")
)

// invitePrefix starts an invite's text, with the invite format.
// invitePrefix2 starts one for a network an older kakel can't reach:
// one whose relays are all hubs it can't reach without TCP (OlderReach).
// An older kakel says such an invite needs a newer kakel, and both
// formats are read alike here.
const (
	invitePrefix  = "kakelnet1."
	invitePrefix2 = "kakelnet2."
)

// Invite is a one-use way into a network, valid for a short time.
//
// It carries the relays to reach, the hash of the roster the joining
// kakel starts from (see Trust), the role the device joins with, and a
// secret. The secret never goes to
// the relay. It derives the enrolment key, whose public half the relay
// is told so it lets the joining kakel in, and the key that seals the
// joining kakel's Enrolment back to the kakel that made the invite.
type Invite struct {
	Network    string  `json:"network"`
	Relays     []Relay `json:"relays"`
	RosterHash []byte  `json:"roster"`
	// Role is what the kakel making the invite chose; the joining
	// kakel cannot ask for another.
	Role   Role   `json:"role"`
	Secret []byte `json:"secret"`
	// Expires is in Unix seconds.
	Expires int64 `json:"expires"`
	// DoorKey is the network's door key, to knock at its hubs with: the
	// roster's, which the joining kakel can't read before it is in.
	DoorKey []byte `json:"doorKey,omitempty"`
	// HubLAN are where the hubs answer at home, which the roster never
	// holds (network/hub.go): a kakel joining there reaches the hub at
	// once, before its public name works.
	HubLAN []HubLAN `json:"hubLAN,omitempty"`
	// Words says that the kakel that made the invite compares four words
	// (JoinWords). One before them leaves it out.
	Words bool `json:"words,omitempty"`
}

// HubLAN is where one hub answers on its LANs, over UDP.
type HubLAN struct {
	// Relay is the relay's Address in the roster.
	Relay string `json:"relay"`
	// Addrs are UDP ip:port.
	Addrs []string `json:"addrs"`
}

// MostInviteLAN is how many LAN addresses an invite carries for one hub.
const MostInviteLAN = 8

// LANOf are the LAN addresses the invite gives for the relay at address.
func (i Invite) LANOf(address string) []string {
	for _, l := range i.HubLAN {
		if l.Relay == address {
			return l.Addrs
		}
	}
	return nil
}

// NewInvite makes an invite into r's network for a device of the role
// given, valid for ttl from now.
func NewInvite(r *Roster, role Role, ttl time.Duration, now time.Time) (Invite, error) {
	if !joinRole(role) {
		return Invite{}, ErrRole
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return Invite{}, fmt.Errorf("network: create an invite: %w", err)
	}
	return Invite{
		Network:    r.Network,
		Relays:     slices.Clone(r.Relays),
		RosterHash: r.Hash(),
		Role:       role,
		Secret:     secret,
		Expires:    now.Add(ttl).Unix(),
		DoorKey:    slices.Clone(r.DoorKey),
		Words:      true,
	}, nil
}

func joinRole(r Role) bool { return r == RoleAdmin || r == RoleServer }

func (i Invite) derive(info string) []byte {
	k, err := hkdf.Key(sha256.New, i.Secret, []byte(i.Network), info, 32)
	if err != nil {
		panic(err) // 32 bytes is always a length HKDF makes.
	}
	return k
}

// EnrolKey is the key the joining kakel shows the relay, as its client
// certificate, until it is in the roster.
func (i Invite) EnrolKey() ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(i.derive("kakel network enrolment key v1"))
}

// ID names the invite, to the relay and in the Store. It comes from
// the enrolment key's public half, so the relay can know it.
func (i Invite) ID() string {
	sum := sha256.Sum256(i.EnrolKey().Public().(ed25519.PublicKey))
	return hex.EncodeToString(sum[:idLen])
}

// Expired reports whether the invite is too old to use at now.
func (i Invite) Expired(now time.Time) bool { return now.Unix() >= i.Expires }

// String writes the invite as one line of text.
func (i Invite) String() string {
	raw, _ := json.Marshal(i) // A struct of strings, bytes and numbers always encodes.
	prefix := invitePrefix
	if !OlderReach(i.Relays) {
		prefix = invitePrefix2
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw)
}

// ParseInvite reads what String wrote, also broken over lines, as mail does with
// a long one.
func ParseInvite(s string) (Invite, error) {
	i, _, err := readInvite(s)
	return i, err
}

// readInvite is ParseInvite with the bytes that the text holds, the same however
// it was pasted.
func readInvite(s string) (Invite, []byte, error) {
	s = strings.Join(strings.Fields(s), "")
	prefix := invitePrefix
	if strings.HasPrefix(s, invitePrefix2) {
		prefix = invitePrefix2
	}
	if !strings.HasPrefix(s, prefix) {
		if strings.HasPrefix(s, "kakelnet") {
			return Invite{}, nil, ErrNewerInvite
		}
		return Invite{}, nil, ErrNotInvite
	}
	// Too long to be one, it isn't decoded at all: the launcher reads
	// whatever is pasted, on every key.
	if len(s)-len(prefix) > base64.RawURLEncoding.EncodedLen(maxSigned) {
		return Invite{}, nil, ErrNotInvite
	}
	raw, err := base64.RawURLEncoding.DecodeString(s[len(prefix):])
	if err != nil || len(raw) > maxSigned {
		return Invite{}, nil, ErrNotInvite
	}
	var i Invite
	if err := decodeStrict(raw, &i); err != nil {
		return Invite{}, nil, ErrNotInvite
	}
	if !ValidID(i.Network) || len(i.Secret) != 32 || len(i.RosterHash) != sha256.Size || !joinRole(i.Role) {
		return Invite{}, nil, ErrNotInvite
	}
	if len(i.DoorKey) != 0 && len(i.DoorKey) != DoorKeySize || len(i.HubLAN) > MostHubHosts {
		return Invite{}, nil, ErrNotInvite
	}
	for _, l := range i.HubLAN {
		if len(l.Addrs) > MostInviteLAN {
			return Invite{}, nil, ErrNotInvite
		}
	}
	return i, raw, nil
}

// Enrolment is what a joining kakel sends back through the relay: its
// keys and the name it goes by, for the approve dialog.
type Enrolment struct {
	Network string `json:"network"`
	Invite  string `json:"invite"`
	Name    string `json:"name"`
	// Device holds the joining kakel's keys. Its ID is the one it will
	// have, DeviceID of its device key. Its role is the invite's:
	// OpenEnrolment sets it, whatever the joining kakel wrote, and
	// clears fields this kakel does not know.
	Device Device `json:"device"`
	// Admin is the public half of the admin key the joining kakel made
	// for itself, when the invite is for an admin: approving it adds the
	// key to the roster's admins. Each admin kakel holds its own admin
	// key. OpenEnrolment clears it for a server.
	Admin ed25519.PublicKey `json:"admin,omitempty"`
	// KnowsWords says that the joining kakel knows the four words (JoinWords),
	// whatever the invite says of them. It is in what the device key signs, so
	// nobody on the way can take it out.
	KnowsWords bool `json:"words,omitempty"`
	// Vault is the joining laptop's or desktop's vault key, nil when it has
	// none, as one from before there were vault keys. What its user compares
	// before they let it in covers it, so the secrets may be given to it with
	// no more questions about who it is. None is taken from a server.
	Vault *VaultKey `json:"vault,omitzero"`
}

type signedEnrolment struct {
	Data []byte `json:"data"`
	Sig  []byte `json:"sig"`
}

// enrolExtra binds a sealed enrolment to its invite.
func (i Invite) enrolExtra() []byte {
	return []byte("kakel-network-enrolment-v1\x00" + i.Network + "\x00" + i.ID())
}

// Enrol makes the joining kakel's sealed enrolment. The device key
// signs it, to show the kakel holds it, and the invite's secret seals
// it, so only the kakel that made the invite opens it and the relay can
// neither read the name nor swap the keys. admin is the public half of
// the joining kakel's own admin key, which an invite for an admin
// needs, and nil for a server. vault is its vault key, nil for none.
func (i Invite) Enrol(name string, d Device, deviceKey ed25519.PrivateKey, admin ed25519.PublicKey, vault *VaultKey) ([]byte, error) {
	if len(deviceKey) != ed25519.PrivateKeySize ||
		!d.DeviceKey.Equal(deviceKey.Public()) {
		return nil, errors.New("network: the device key does not match the device")
	}
	if i.Role == RoleAdmin && len(admin) != ed25519.PublicKeySize {
		return nil, errors.New("network: an admin joins with an admin key of its own")
	}
	if i.Role != RoleAdmin {
		admin, vault = nil, nil
	}
	e := Enrolment{Network: i.Network, Invite: i.ID(), Name: name, Device: d, Admin: admin, Vault: vault, KnowsWords: true}
	return i.sealEnrolment(e, deviceKey)
}

// sealEnrolment signs and seals e for Enrol.
func (i Invite) sealEnrolment(e Enrolment, deviceKey ed25519.PrivateKey) ([]byte, error) {
	data, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("network: encode the enrolment: %w", err)
	}
	sig, err := sign(deviceKey, domainEnrol, i.Network, data)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(signedEnrolment{Data: data, Sig: sig})
	if err != nil {
		return nil, fmt.Errorf("network: encode the enrolment: %w", err)
	}
	nonce, box, err := sealbox.Seal(i.derive("kakel network enrolment box v1"), plain, i.enrolExtra())
	if err != nil {
		return nil, fmt.Errorf("network: seal the enrolment: %w", err)
	}
	return append(nonce, box...), nil
}

// openSealed opens an enrolment, checks that the device key in it signed it, and
// hands back what was signed too.
func (i Invite) openSealed(sealed []byte) (Enrolment, []byte, error) {
	const nonceSize = 24
	if len(sealed) < nonceSize || len(sealed) > maxSigned {
		return Enrolment{}, nil, ErrMalformed
	}
	plain, err := sealbox.Open(i.derive("kakel network enrolment box v1"),
		sealed[:nonceSize], sealed[nonceSize:], i.enrolExtra())
	if err != nil {
		return Enrolment{}, nil, ErrForged
	}
	var se signedEnrolment
	if err := decodeStrict(plain, &se); err != nil {
		return Enrolment{}, nil, err
	}
	if len(se.Data) == 0 {
		return Enrolment{}, nil, ErrMalformed
	}
	var e Enrolment
	if err := decodeStrict(se.Data, &e); err != nil {
		return Enrolment{}, nil, err
	}
	if err := verify(e.Device.DeviceKey, domainEnrol, i.Network, se.Data, se.Sig); err != nil {
		return Enrolment{}, nil, err
	}
	return e, se.Data, nil
}

// OpenEnrolment opens an enrolment made with this invite. It refuses
// one that is late, or not sealed and signed as Enrol does. The device
// it hands back has the invite's role, and none of the fields this
// kakel does not know: those would go into the roster an admin signs.
// Whether the invite was used already is the Store's to say: open
// enrolments with Store.Enrol, which marks the invite used once this
// succeeds.
func (i Invite) OpenEnrolment(sealed []byte, now time.Time) (Enrolment, error) {
	if i.Expired(now) {
		return Enrolment{}, ErrInviteExpired
	}
	e, _, err := i.openSealed(sealed)
	if err != nil {
		return Enrolment{}, err
	}
	if len(e.Name) > 200 {
		return Enrolment{}, fmt.Errorf("%w: the name is too long", ErrMalformed)
	}
	if e.Network != i.Network || e.Invite != i.ID() {
		return Enrolment{}, ErrForged
	}
	// The device must be one a roster would take.
	if err := e.Device.check(); err != nil {
		return Enrolment{}, err
	}
	// An admin brings its own admin key; a server holds none.
	if i.Role == RoleAdmin {
		if len(e.Admin) != ed25519.PublicKeySize {
			return Enrolment{}, fmt.Errorf("%w: an admin joins with an admin key of its own", ErrMalformed)
		}
	} else {
		e.Admin, e.Vault = nil, nil
	}
	e.Device.Role = i.Role
	joins := e.Device
	joins.Admin = e.Admin
	if e.Vault != nil && e.Vault.Check(i.Network, joins) != nil {
		return Enrolment{}, fmt.Errorf("%w: the vault key is not the joining computer's", ErrMalformed)
	}
	e.Device.Unknown = nil
	return e, nil
}
