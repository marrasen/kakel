//go:build !js

package relay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/marrasen/kakel/network"
)

// The files that say whose a network relay is, in its -dir beside its
// key.
const (
	// NetworkOwnerFile names the network the relay belongs to, written
	// when the first roster is taken. A wipe of the roster and the
	// records keeps it, so the relay then takes only that network's
	// chain back.
	NetworkOwnerFile = "network_owner"
	// NetworkClaimFile holds the hash of the claim token a relay with no
	// owner printed. The first roster pushed must carry the token.
	NetworkClaimFile = "network_claim"
)

// networkOwner is what network_owner holds: the network, the hash of
// the first roster version the relay took, and the recovery key of the
// newest it holds.
type networkOwner struct {
	Network     string            `json:"network"`
	Genesis     []byte            `json:"genesis"`
	RecoveryKey ed25519.PublicKey `json:"recoveryKey"`
	// Newest and NewestHash are the newest roster version the relay
	// held, so after a wipe it takes back no older chain: a removed
	// device can't push the roster from before its removal.
	Newest     uint64 `json:"newest,omitempty"`
	NewestHash []byte `json:"newestHash,omitempty"`
}

// claimBytes is how many random bytes a claim token carries.
const claimBytes = 20

// claimText writes a token's bytes the way people read them: base32 in
// groups of four.
var claimText = base32.StdEncoding.WithPadding(base32.NoPadding)

// newClaim makes a claim token, and the hash the relay keeps of it.
func newClaim() (token string, sum []byte, err error) {
	b := make([]byte, claimBytes)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	raw := strings.ToLower(claimText.EncodeToString(b))
	var groups []string
	for len(raw) > 4 {
		groups, raw = append(groups, raw[:4]), raw[4:]
	}
	token = strings.Join(append(groups, raw), "-")
	return token, claimSum(token), nil
}

// claimSum is the hash of a token as typed: case, spaces and dashes do
// not count.
func claimSum(token string) []byte {
	t := strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(token)))
	sum := sha256.Sum256([]byte("kakel-network-claim-v1\x00" + t))
	return sum[:]
}

// NewNetworkClaim makes a new claim token for the network relay kept in
// dir, replacing the one before, and returns it to print. The first
// roster pushed to the relay must carry it (RosterPush.Claim). A relay
// that belongs to a network already takes no token.
func NewNetworkClaim(dir string) (string, error) {
	owner, err := readOwner(dir)
	if err != nil {
		return "", err
	}
	if owner != nil {
		return "", fmt.Errorf("the network relay belongs to network %s already; to give it to another, remove %s in %s",
			owner.Network, NetworkOwnerFile, dir)
	}
	token, sum, err := newClaim()
	if err != nil {
		return "", err
	}
	if err := writeWhole(filepath.Join(dir, NetworkClaimFile), []byte(hex.EncodeToString(sum)+"\n")); err != nil {
		return "", fmt.Errorf("keep the claim token: %w", err)
	}
	return token, nil
}

// ClaimHere makes a claim token for the network relay, held in memory
// only, for a hub that claims itself: the desktop kakel that runs it
// makes the network with it at once. Nothing is written, so a token
// never used is gone with the program. A relay that belongs to a
// network already takes none.
func (s *NetworkServer) ClaimHere() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner != nil {
		return "", errors.New("the hub belongs to a network already")
	}
	token, sum, err := newClaim()
	if err != nil {
		return "", err
	}
	s.heldClaim = sum
	return token, nil
}

// heldClaimFitsLocked reports whether token is the one ClaimHere made.
func (s *NetworkServer) heldClaimFitsLocked(token string) bool {
	return token != "" && s.heldClaim != nil && subtle.ConstantTimeCompare(s.heldClaim, claimSum(token)) == 1
}

// claimFits reports whether token is the one the relay kept in dir
// printed, and false when there is none.
func claimFits(dir, token string) bool {
	if token == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, NetworkClaimFile))
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(want) != sha256.Size {
		return false
	}
	return subtle.ConstantTimeCompare(want, claimSum(token)) == 1
}

// claimOpen reports whether a claim token is waiting in dir.
func claimOpen(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, NetworkClaimFile))
	return err == nil
}

// readOwner reads network_owner, nil when there is none.
func readOwner(dir string) (*networkOwner, error) {
	b, err := os.ReadFile(filepath.Join(dir, NetworkOwnerFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var o networkOwner
	if err := json.Unmarshal(b, &o); err != nil || !network.ValidID(o.Network) ||
		len(o.Genesis) != sha256.Size || len(o.RecoveryKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%s in %s is not what a network relay writes", NetworkOwnerFile, dir)
	}
	return &o, nil
}

// writeOwner keeps o as network_owner, and lets the claim token go.
func writeOwner(dir string, o *networkOwner) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	if err := writeWhole(filepath.Join(dir, NetworkOwnerFile), b); err != nil {
		return err
	}
	for _, f := range []string{NetworkClaimFile, NetworkClaimTokenFile} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// ownerFor is what network_owner says for a chain the relay took first.
func ownerFor(chain []*network.Roster) *networkOwner {
	newest := chain[len(chain)-1]
	return &networkOwner{Network: newest.Network, Genesis: chain[0].Hash(),
		RecoveryKey: bytes.Clone(newest.RecoveryKey), Newest: newest.Version, NewestHash: newest.Hash()}
}

// takesBack reports why a relay that belongs to o, and lost its roster,
// does not take chain back, or "". It takes the chain of its own
// network only: one starting at the first version it took, or one with
// a vouch the recorded recovery key made for a version in it.
func (o *networkOwner) takesBack(chain []*network.Roster, vouch *network.RecoveryVouch) string {
	if chain[0].Network != o.Network {
		return "this relay belongs to another network"
	}
	if o.Newest > 0 && !slices.ContainsFunc(chain, func(r *network.Roster) bool {
		return r.Version == o.Newest && bytes.Equal(r.Hash(), o.NewestHash)
	}) {
		return fmt.Sprintf("this relay held version %d of the roster; it takes back only a chain that reaches it", o.Newest)
	}
	if bytes.Equal(chain[0].Hash(), o.Genesis) {
		return ""
	}
	if vouch != nil {
		for _, r := range chain {
			if r.Version == vouch.Version && bytes.Equal(r.RecoveryKey, o.RecoveryKey) &&
				network.CheckVouch(r, vouch.Sig) == nil {
				return ""
			}
		}
	}
	return "this relay lost its roster: it takes the network's chain back from its first version, or with the recovery code's vouch"
}
