//go:build !js

package relay

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/marrasen/kakel/network"
)

// The hub on a server (review/network-from-nothing-plan.md, "The hub on
// a server"): kakel -serve -hub runs a hub with no network yet, and
// prints one line, kakelhub1., that a laptop or desktop pastes to claim
// it. The line holds all that claiming takes: where the hub answers, its
// pin, its door key, its WireGuard key, its claim token, and the keys of
// the kakel that runs it, which claiming makes one of your kakels, as a
// server. The same line stays good until it is used, across restarts.

// hubLinePrefix starts a hub's line.
const hubLinePrefix = "kakelhub1."

// mostHubLine is the longest line read at all: a field takes whatever is
// pasted, on every key.
const mostHubLine = 4096

// HubLine is what a hub on a server prints for its owner to paste.
type HubLine struct {
	// Port is the hub's one UDP port, WireGuard's too.
	Port int `json:"port"`
	// Hosts are its public names or addresses, -hub-name, best first.
	Hosts []string `json:"hosts,omitempty"`
	// LAN are where it answers at home, ip:port, tried beside the hosts
	// before any port is forwarded.
	LAN []string `json:"lan,omitempty"`
	// TCP says it also listens on TCP, at the same port.
	TCP bool `json:"tcp,omitempty"`
	// Pin is the hub's certificate's fingerprint, Door its door key, and
	// WireGuard its WireGuard public key, for phones.
	Pin       []byte `json:"pin"`
	Door      []byte `json:"door"`
	WireGuard []byte `json:"wg"`
	// Token is the claim token: the first roster pushed must carry it.
	Token string `json:"token"`
	// Device, Host and Box are the public keys of the kakel that runs
	// the hub: claiming puts it in the roster, as a server.
	Device ed25519.PublicKey `json:"device"`
	Host   ed25519.PublicKey `json:"host"`
	Box    []byte            `json:"box"`
}

// String writes the line: kakelhub1. and the rest in base64.
func (l HubLine) String() string {
	raw, _ := json.Marshal(l) // Strings, bytes and numbers always encode.
	return hubLinePrefix + base64.RawURLEncoding.EncodeToString(raw)
}

// Kakel is the roster's line for the kakel that runs the hub, as a
// server.
func (l HubLine) Kakel() network.Device {
	return network.Device{ID: network.DeviceID(l.Device), Role: network.RoleServer,
		DeviceKey: bytes.Clone(l.Device), HostKey: bytes.Clone(l.Host), BoxKey: bytes.Clone(l.Box)}
}

// IsHubLine reports whether s looks like a hub's line, so a field it was
// pasted into takes it whole.
func IsHubLine(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), hubLinePrefix) || anyHubLine.MatchString(s)
}

// anyHubLine is a hub's line of this kakel's or a newer one's, with text
// around it or not. It is long, which a server called kakelhub2 is not.
var anyHubLine = regexp.MustCompile(`(?:^|\s)kakelhub\d+\.[A-Za-z0-9_-]{40,}`)

// ParseHubLine reads what HubLine.String wrote. What kakel printed around
// it may come along: only the line is read. An error never says a piece
// of the line, as it holds the claim token and goes to the Window Log.
func ParseHubLine(s string) (HubLine, error) {
	all := s
	s = strings.TrimSpace(s)
	if i := strings.Index(s, hubLinePrefix); i >= 0 {
		s = s[i:]
	}
	if f := strings.Fields(s); len(f) > 0 {
		s = f[0]
	}
	if !strings.HasPrefix(s, hubLinePrefix) {
		if strings.HasPrefix(s, "kakelhub") || anyHubLine.MatchString(all) {
			return HubLine{}, errors.New("this hub's line needs a newer kakel: update kakel, then paste it again")
		}
		return HubLine{}, errors.New("that is not a hub's line: it starts with kakelhub1.")
	}
	whole := errors.New("the hub's line is cut short or changed: copy the whole line kakel -serve -hub printed, or print it again with kakel -hub-claim")
	if len(s) > mostHubLine {
		return HubLine{}, whole
	}
	raw, err := base64.RawURLEncoding.DecodeString(s[len(hubLinePrefix):])
	if err != nil {
		return HubLine{}, whole
	}
	var l HubLine
	if err := json.Unmarshal(raw, &l); err != nil {
		return HubLine{}, whole
	}
	switch {
	case l.Port < 1 || l.Port > 65535, len(l.Pin) != 32, len(l.Door) != DoorKeyBytes, len(l.WireGuard) != 32,
		l.Token == "", len(l.Device) != ed25519.PublicKeySize, len(l.Host) != ed25519.PublicKeySize, len(l.Box) != 32:
		return HubLine{}, whole
	case len(l.Hosts) > network.MostHubHosts, len(l.LAN) > network.MostInviteLAN:
		return HubLine{}, whole
	}
	for _, h := range l.Hosts {
		if network.CheckHubHost(h) != nil {
			return HubLine{}, whole
		}
	}
	for _, a := range l.LAN {
		if _, _, err := net.SplitHostPort(a); err != nil {
			return HubLine{}, whole
		}
	}
	return l, nil
}

// NetworkClaimTokenFile keeps, beside the hash in NetworkClaimFile, the
// claim token itself of a hub on a server, so its line stays the same
// across restarts until it is used: kakel -hub-claim prints it again. It
// goes when the hub is claimed.
const NetworkClaimTokenFile = "network_claim_token"

// HubClaim is what a hub kept in a folder needs to print its line: its
// pin, door key and WireGuard key, and its claim token. Fresh says the
// token was made now, so the line was never printed before.
type HubClaim struct {
	Pin, Door []byte
	WireGuard [32]byte
	Token     string
	Fresh     bool
}

// ErrHubClaimed says a hub belongs to a network already, so it has no
// line to print.
var ErrHubClaimed = errors.New("this hub belongs to a network already: it has no line to print")

// KeptHubClaim is the claim of the hub kept in dir: its keys, made the
// first time as a start makes them, and its claim token, the one kept
// while it still fits, or a new one. A hub that belongs to a network has
// none: ErrHubClaimed.
func KeptHubClaim(dir string) (HubClaim, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return HubClaim{}, err
	}
	owner, err := readOwner(dir)
	if err != nil {
		return HubClaim{}, err
	}
	if owner != nil {
		return HubClaim{}, ErrHubClaimed
	}
	var c HubClaim
	if _, c.Pin, err = networkCert(networkKeyPath(dir)); err != nil {
		return HubClaim{}, err
	}
	if c.Door, err = keptDoorKey(dir); err != nil {
		return HubClaim{}, err
	}
	if _, c.WireGuard, err = wireGuardKey(filepath.Join(dir, WireGuardKeyFile), func(string, ...any) {}); err != nil {
		return HubClaim{}, err
	}
	path := filepath.Join(dir, NetworkClaimTokenFile)
	if b, err := os.ReadFile(path); err == nil {
		if token := strings.TrimSpace(string(b)); claimFits(dir, token) {
			c.Token = token
			return c, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return HubClaim{}, err
	}
	if c.Token, err = NewNetworkClaim(dir); err != nil {
		return HubClaim{}, err
	}
	if err := writeWhole(path, []byte(c.Token+"\n")); err != nil {
		return HubClaim{}, fmt.Errorf("keep the claim token: %w", err)
	}
	c.Fresh = true
	return c, nil
}

// Genesis is the hash of the first roster version the relay took, the
// one its claim token let in, and nil while it belongs to no network: the
// kakel that runs the hub trusts the roster from there.
func (s *NetworkServer) Genesis() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner == nil {
		return nil
	}
	return bytes.Clone(s.owner.Genesis)
}

// SetHubKakel says which kakel runs the hub: the one its line names. The
// hub then takes its first network only when the roster lists that
// kakel with these keys, so a line changed on its way, with another
// kakel's keys in it, claims nothing. Call it before StartHub.
func (s *NetworkServer) SetHubKakel(d network.Device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hubKakel = &d
}

// claimRefusedLocked is what a claim without the right token is told.
func (s *NetworkServer) claimRefusedLocked() string {
	if s.hubKakel != nil {
		return hubClaimRefused
	}
	return claimRefused
}

// otherKakelLocked says why the first network is not taken when device,
// which finds a kakel in it by ID, doesn't give the hub's own with its
// keys; "" when it does, and for a relay on its own.
func (s *NetworkServer) otherKakelLocked(device func(id string) (network.Device, bool)) string {
	own := s.hubKakel
	if own == nil {
		return ""
	}
	if d, in := device(own.ID); in && sameKakel(d, *own) {
		return ""
	}
	return "the line names another kakel than the one that runs this hub, whose device key is " + own.Fingerprint() +
		": the line was changed on its way, or is an old one. Copy it again from the server, where kakel -hub-claim prints it"
}

// sameKakel reports whether a and b are one kakel, with the same keys.
func sameKakel(a, b network.Device) bool {
	return a.ID == b.ID && bytes.Equal(a.DeviceKey, b.DeviceKey) && bytes.Equal(a.HostKey, b.HostKey) && bytes.Equal(a.BoxKey, b.BoxKey)
}

// claimAskedLocked answers RosterPush.Kakel, and changes nothing. Who
// lacks the token learns nothing of the hub's kakel.
func (s *NetworkServer) claimAskedLocked(p RosterPush) (int, string) {
	if s.owner != nil {
		return http.StatusForbidden, "this hub was claimed already"
	}
	if !claimFits(s.dir, p.Claim) && !s.heldClaimFitsLocked(p.Claim) {
		return http.StatusForbidden, s.claimRefusedLocked()
	}
	if why := s.otherKakelLocked(func(string) (network.Device, bool) { return *p.Kakel, true }); why != "" {
		return http.StatusForbidden, why
	}
	return http.StatusOK, ""
}

// HubEntry is the hub's own entry in the newest roster it holds, and
// false when it holds none.
func (s *NetworkServer) HubEntry() (network.Relay, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.rosters.newest(); r != nil {
		for _, rl := range r.Relays {
			if rl.Hub != nil && bytes.Equal(rl.Pin, s.cur.pin) {
				return rl, true
			}
		}
	}
	return network.Relay{}, false
}
