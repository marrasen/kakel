//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/marrasen/kakel/network"
)

// CheckState is what kakel -relay -check found at a network relay's
// address.
type CheckState int

const (
	// CheckUnreachable: no TCP connection to the address.
	CheckUnreachable CheckState = iota
	// CheckPortOpen: the port is open, and no fingerprint was given to
	// check more with.
	CheckPortOpen
	// CheckNoAnswer: the port is open, but closed without a byte when
	// named by the fingerprint given. The fingerprint is wrong, or no
	// kakel network relay listens there.
	CheckNoAnswer
	// CheckOtherPin: something answered to the name, but showed another
	// certificate than the fingerprint given.
	CheckOtherPin
	// CheckClaimed: the relay with the fingerprint given turned away a
	// key that is not in its network. It belongs to a network.
	CheckClaimed
	// CheckUnclaimed: the relay belongs to no network yet and waits for
	// its claim token.
	CheckUnclaimed
	// CheckEmpty: the relay belongs to a network but lost its roster. It
	// takes it back from the first of that network's kakels to reach it.
	CheckEmpty
)

// Fine reports whether the state is a relay a kakel can reach and use.
func (s CheckState) Fine() bool { return s == CheckClaimed || s == CheckUnclaimed || s == CheckEmpty }

// CheckResult is what kakel -relay -check found, and what to say about
// it.
type CheckResult struct {
	State CheckState
	// Seen is the fingerprint the relay showed, when it showed one.
	Seen string
	// Err is why the address could not be reached, or what went wrong.
	Err error
}

// claimRefused is what a new relay answers a first roster without its
// claim token. kakel -relay -check looks for it.
const claimRefused = "a new relay takes its first roster with the claim token it printed;" +
	" kakel -relay -network-claim prints a new one"

// checkWithin is how long each step of a check may take.
const checkWithin = 10 * time.Second

// CheckNetworkRelay checks from outside the network relay at addr, as
// host:port: whether the port is reachable, whether the relay there has
// the certificate pin names, and whether it belongs to a network yet.
// A nil pin checks the port alone.
//
// It asks only what the relay answers any caller: the TLS handshake,
// with a key made for the check, and on an empty relay a first roster
// with no claim token, which the relay turns away. So it learns nothing
// a stranger could not.
func CheckNetworkRelay(ctx context.Context, addr string, pin []byte) CheckResult {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return CheckResult{State: CheckUnreachable, Err: fmt.Errorf("%q is not host:port: %w", addr, err)}
	}
	dctx, cancel := context.WithTimeout(ctx, checkWithin)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(dctx, "tcp", addr)
	if err != nil {
		return CheckResult{State: CheckUnreachable, Err: err}
	}
	if pin == nil {
		_ = conn.Close()
		return CheckResult{State: CheckPortOpen}
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		_ = conn.Close()
		return CheckResult{State: CheckUnreachable, Err: err}
	}
	cfg, err := clientTLS(pin, key)
	if err != nil {
		_ = conn.Close()
		return CheckResult{State: CheckUnreachable, Err: err}
	}
	var seen []byte
	pinCheck := cfg.VerifyConnection
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) > 0 {
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			seen = sum[:]
		}
		return pinCheck(cs)
	}
	tc := tls.Client(conn, cfg)
	err = tc.HandshakeContext(dctx)
	_ = tc.Close()
	switch {
	case seen != nil && !bytes.Equal(seen, pin):
		return CheckResult{State: CheckOtherPin, Seen: Fingerprint(seen), Err: err}
	case seen == nil:
		return CheckResult{State: CheckNoAnswer, Err: err}
	}
	// A handshake that failed after the pin matched is the relay
	// turning the key away, which the next step finds too.

	// The relay is the one pinned. A relay with a roster, or with no
	// claim token waiting, turns this key away; an empty one that lets
	// strangers in hands back no roster versions.
	c := &NetworkClient{Addr: addr, Pin: pin, Key: key}
	defer c.Close()
	rctx, cancel2 := context.WithTimeout(ctx, checkWithin)
	defer cancel2()
	pull, err := c.Rosters(rctx, 0)
	if err != nil || len(pull.Rosters) > 0 {
		return CheckResult{State: CheckClaimed, Seen: Fingerprint(pin)}
	}
	probe, err := probeRoster(key)
	if err != nil {
		return CheckResult{State: CheckClaimed, Seen: Fingerprint(pin), Err: err}
	}
	_, err = c.PushRosters(rctx, RosterPush{Rosters: []network.SignedRoster{probe}})
	var refused *NetRefusedError
	switch {
	case errors.As(err, &refused) && refused.Status == http.StatusForbidden && refused.Why == claimRefused:
		return CheckResult{State: CheckUnclaimed, Seen: Fingerprint(pin)}
	case errors.As(err, &refused) && refused.Status == http.StatusForbidden:
		return CheckResult{State: CheckEmpty, Seen: Fingerprint(pin)}
	default:
		// No relay of this release takes a roster without a token or its
		// own network's chain.
		return CheckResult{State: CheckClaimed, Seen: Fingerprint(pin), Err: err}
	}
}

// probeRoster is version 1 of a network made for the check alone,
// listing key, so an empty relay says what it would want to take it.
func probeRoster(key ed25519.PrivateKey) (network.SignedRoster, error) {
	_, admin, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return network.SignedRoster{}, err
	}
	host, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return network.SignedRoster{}, err
	}
	box, err := network.NewBoxKey()
	if err != nil {
		return network.SignedRoster{}, err
	}
	code, err := network.NewRecoveryCode()
	if err != nil {
		return network.SignedRoster{}, err
	}
	dk, err := network.NewDataKey()
	if err != nil {
		return network.SignedRoster{}, err
	}
	pub := key.Public().(ed25519.PublicKey)
	signed, _, err := network.Sign(network.Roster{
		Network: network.NewID(),
		Version: 1,
		Devices: []network.Device{{ID: network.DeviceID(pub), Role: network.RoleAdmin, DeviceKey: pub,
			HostKey: host, BoxKey: box.PublicKey().Bytes()}},
		Admins:         []ed25519.PublicKey{admin.Public().(ed25519.PublicKey)},
		RecoveryKey:    code.AdminKey().Public().(ed25519.PublicKey),
		RecoveryBoxKey: code.BoxKey().PublicKey().Bytes(),
		Epoch:          1,
		KeyCheck:       dk.Check(),
	}, admin)
	return signed, err
}

// Say is the check's result in words, a line or two.
func (r CheckResult) Say(addr string) string {
	switch r.State {
	case CheckUnreachable:
		return fmt.Sprintf("%s cannot be reached: %v.\nCheck the port forward, the firewall, and that the name points at the right address.", addr, r.Err)
	case CheckPortOpen:
		return fmt.Sprintf("%s is reachable: its port is open.\nGive -fingerprint to check it is your relay.", addr)
	case CheckNoAnswer:
		return fmt.Sprintf("%s is reachable, but closed the connection without a word.\n"+
			"The fingerprint is wrong, or no kakel network relay listens on that port.", addr)
	case CheckOtherPin:
		return fmt.Sprintf("%s answered with fingerprint %s, not the one given.\n"+
			"Do not use it: something other than your relay is answering there.", addr, r.Seen)
	case CheckClaimed:
		return fmt.Sprintf("%s is reachable and its fingerprint matches.\n"+
			"It is claimed: it turned away a key not in its network. (Or no claim token waits: start it again, or run kakel -relay -network-claim.)", addr)
	case CheckUnclaimed:
		return fmt.Sprintf("%s is reachable and its fingerprint matches.\n"+
			"It is unclaimed: it waits for its claim token, given when making the network.", addr)
	case CheckEmpty:
		return fmt.Sprintf("%s is reachable and its fingerprint matches.\n"+
			"It belongs to a network but holds no roster: it takes it back from the first of that network's kakels to reach it.", addr)
	}
	return ""
}
