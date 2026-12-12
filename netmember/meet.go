package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
)

// Your kakels reach each other: who the roster lets in to this kakel,
// how this kakel signs in to another, and what two kakels of the network
// say as they meet over serve.

// LetIn are the kakels the roster r lets in to this one, self: every
// admin device, laptops and desktops, which get Everything. A server
// device gets nothing on the user's other kakels by default.
func LetIn(r *network.Roster, self string) []network.Device {
	if r == nil {
		return nil
	}
	var out []network.Device
	for _, d := range r.Devices {
		if d.ID != self && d.Role == network.RoleAdmin {
			out = append(out, d)
		}
	}
	return out
}

// Allowed are the keys of the kakels r lets in to self, named by names
// (device ID to name) where it has one, for serve.
func Allowed(r *network.Roster, self string, names map[string]string) *serve.Allowed {
	var lines []string
	for _, d := range LetIn(r, self) {
		pub, err := ssh.NewPublicKey(d.DeviceKey)
		if err != nil {
			continue
		}
		name := strings.Join(strings.Fields(names[d.ID]), " ")
		if name == "" {
			name = "kakel " + network.IDPrefix(d.ID)
		}
		lines = append(lines, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))+" "+name)
	}
	a, err := serve.ParseAllowed([]byte(strings.Join(lines, "\n")), "the network's roster")
	if err != nil {
		return &serve.Allowed{}
	}
	return a
}

// LetsIn reports whether key, an SSH public key as its wire bytes, is
// the device key of a kakel the roster held lets in to this one.
func (m *Member) LetsIn(key []byte) bool {
	r, err := m.Roster()
	if err != nil {
		return false
	}
	for _, d := range LetIn(r, m.Info.Device) {
		pub, err := ssh.NewPublicKey(d.DeviceKey)
		if err == nil && bytes.Equal(pub.Marshal(), key) {
			return true
		}
	}
	return false
}

// DeviceSigner is this kakel's device key, to sign in to another kakel
// of the network with.
func (m *Member) DeviceSigner() (ssh.Signer, error) { return ssh.NewSignerFromKey(m.Keys.Device) }

// HostSigner is this kakel's network host key, which it shows the kakels
// of its network that reach it through the relay.
func (m *Member) HostSigner() (ssh.Signer, error) { return ssh.NewSignerFromKey(m.Keys.Host) }

// HostKeyOf is the network host key the roster lists for device, as an
// SSH key.
func HostKeyOf(r *network.Roster, device string) (ssh.PublicKey, error) {
	if r == nil {
		return nil, network.ErrNoRoster
	}
	d, ok := r.Device(device)
	if !ok {
		return nil, fmt.Errorf("the network's roster no longer lists the kakel %s", network.IDPrefix(device))
	}
	return ssh.NewPublicKey(ed25519.PublicKey(d.HostKey))
}

// Hello is where this kakel stands in its network, to say to another as
// they meet: the roster version and the record heads held. It is false
// while it holds no roster.
func (m *Member) Hello() (serve.NetHello, bool) {
	r, err := m.Roster()
	if err != nil {
		return serve.NetHello{}, false
	}
	h := serve.NetHello{Network: r.Network, Roster: r.Version}
	if heads, err := m.Store.Heads(); err == nil && len(heads) > 0 {
		h.Heads, _ = json.Marshal(heads)
	}
	return h, true
}

// After are the signed roster versions held after v, for a kakel that is
// behind.
func (m *Member) After(v uint64) json.RawMessage {
	rs, err := m.Store.Rosters(v)
	if err != nil || len(rs) == 0 {
		return nil
	}
	raw, _ := json.Marshal(rs)
	return raw
}

// heardWithin is how long Heard asks the relays about a fork the
// recovery key signed.
const heardWithin = 30 * time.Second

// mostHandedOver is how many roster versions one kakel takes from
// another in one meeting.
const mostHandedOver = 1000

// Heard takes what another kakel of the network said as they met: the
// roster versions it handed over, each checked along the chain held, and
// the heads, each checked against the roster. It reports whether it took
// a newer roster. A version that does not follow, or a head that does
// not check, is left, and said in the error.
func (m *Member) Heard(h serve.NetHello) (bool, error) {
	r, err := m.Roster()
	if err != nil {
		return false, err
	}
	if h.Network != r.Network {
		return false, errors.New("that kakel is in another network")
	}
	var errs []error
	took := false
	if len(h.Rosters) > 0 {
		var rs []network.SignedRoster
		if err := json.Unmarshal(h.Rosters, &rs); err != nil {
			return false, fmt.Errorf("the rosters handed over could not be read: %w", err)
		}
		if len(rs) > mostHandedOver {
			rs = rs[:mostHandedOver]
		}
		// A version the recovery key signed is checked against what every
		// relay holds first (takeRoster), which takes a moment.
		ctx, cancel := context.WithTimeout(context.Background(), heardWithin)
		defer cancel()
		for _, sr := range rs {
			if err := m.takeRoster(ctx, sr); err != nil {
				errs = append(errs, fmt.Errorf("a roster handed over doesn't check: %w", err))
			}
		}
		now, err := m.Roster()
		if err != nil {
			return false, err
		}
		took = now.Version != r.Version || !slices.Equal(now.Hash(), r.Hash())
		r = now
	}
	if len(h.Heads) > 0 {
		var heads []network.SignedHead
		if err := json.Unmarshal(h.Heads, &heads); err != nil {
			errs = append(errs, fmt.Errorf("the heads handed over could not be read: %w", err))
		}
		for _, sh := range heads {
			if _, err := network.OpenHead(r, sh); err != nil {
				errs = append(errs, fmt.Errorf("a head handed over doesn't check: %w", err))
				continue
			}
			if err := m.Store.PutHead(sh); err != nil && !errors.Is(err, network.ErrHeadOld) {
				errs = append(errs, err)
			}
		}
	}
	return took, errors.Join(errs...)
}
