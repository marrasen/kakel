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
	// CheckNoAnswer: the port is open, but nothing there finished a TLS
	// handshake to the name the fingerprint gives. A kakel network relay
	// with another fingerprint closes without a byte; another service may
	// greet first, or answer in another tongue.
	CheckNoAnswer
	// CheckOtherPin: a TLS server answered to the name, but showed
	// another certificate than the fingerprint given. A kakel network
	// relay never does: it is another program, as a web server that
	// answers every name.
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
	// CheckFailed: the relay with the fingerprint given answered, but the
	// check could not finish: a timeout, a dropped connection, or an
	// answer no relay of this release gives. Err says which.
	CheckFailed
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

// claimRefused is what a new hub that kakel -relay -network-listen runs
// answers a first roster without its claim token. kakel -relay -check
// looks for it, also in an older kakel, so it keeps the words older
// releases sent: they say relay, and are compared, not shown.
const claimRefused = "a new relay takes its first roster with the claim token it printed;" +
	" kakel -relay -network-claim prints a new one"

// claimRefusedHub is claimRefused as a build between releases sent it,
// which a check takes too.
const claimRefusedHub = "a new hub takes its first roster with the claim token it printed;" +
	" kakel -relay -network-claim prints a new one"

// hubClaimRefused is claimRefused from a hub kakel -serve -hub runs,
// whose token is in its line.
const hubClaimRefused = "a new hub takes its first network with the claim token in its line;" +
	" kakel -hub-claim on the server prints the line again"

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
	var pull RosterPull
	status, err := c.do(rctx, http.MethodGet, netRoster+"?after=0", nil, &pull)
	var cut *cutAtSignIn
	switch {
	case turnedAway(status, err) || errors.As(err, &cut) && refusesKey(ctx, addr, pin, key):
		return CheckResult{State: CheckClaimed, Seen: Fingerprint(pin)}
	case err != nil:
		return CheckResult{State: CheckFailed, Seen: Fingerprint(pin), Err: err}
	case len(pull.Rosters) > 0:
		return CheckResult{State: CheckFailed, Seen: Fingerprint(pin),
			Err: errors.New("it handed its roster to a key not in its network")}
	}
	probe, err := probeRoster(key)
	if err != nil {
		return CheckResult{State: CheckFailed, Seen: Fingerprint(pin), Err: err}
	}
	_, err = c.PushRosters(rctx, RosterPush{Rosters: []network.SignedRoster{probe}})
	var refused *NetRefusedError
	switch {
	case errors.As(err, &refused) && refused.Status == http.StatusForbidden && (refused.Why == claimRefused || refused.Why == claimRefusedHub || refused.Why == hubClaimRefused):
		return CheckResult{State: CheckUnclaimed, Seen: Fingerprint(pin)}
	case errors.As(err, &refused) && refused.Status == http.StatusForbidden:
		return CheckResult{State: CheckEmpty, Seen: Fingerprint(pin)}
	case turnedAway(0, err):
		return CheckResult{State: CheckClaimed, Seen: Fingerprint(pin)}
	case err == nil:
		// No relay of this release takes a roster without a token or its
		// own network's chain.
		return CheckResult{State: CheckFailed, Seen: Fingerprint(pin),
			Err: errors.New("it took a roster with no claim token")}
	}
	return CheckResult{State: CheckFailed, Seen: Fingerprint(pin), Err: err}
}

// refusesKey reports whether the relay turns key away at the handshake, when
// nothing more is sent. It does so with a TLS alert, and closes. With a request
// still unread it closes with a reset, and Windows then throws the alert away
// before it is read. With nothing unread the alert arrives.
func refusesKey(ctx context.Context, addr string, pin []byte, key ed25519.PrivateKey) bool {
	cfg, err := clientTLS(pin, key)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, checkWithin/2)
	defer cancel()
	conn, err := (&tls.Dialer{Config: cfg}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return turnedAway(0, err)
	}
	defer func() { _ = conn.Close() }()
	// A relay that takes the key waits for a request, and says nothing.
	if end, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(end)
	}
	_, err = conn.Read(make([]byte, 1))
	return turnedAway(0, err)
}

// turnedAway reports whether a request to a relay was turned away for
// its key: a TLS handshake the relay refused, or a 403. Nothing else
// says a relay is claimed: a timeout, a 429 or a dropped connection
// says only that the check did not finish.
func turnedAway(status int, err error) bool {
	if status == http.StatusForbidden {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "remote error"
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
		return fmt.Sprintf("%s is reachable: its port is open.\nGive -fingerprint to check it is your hub.", addr)
	case CheckNoAnswer:
		return fmt.Sprintf("%s is reachable, but did not answer as a kakel hub with that fingerprint.\n"+
			"The fingerprint is wrong, or something else listens on that port.", addr)
	case CheckOtherPin:
		return fmt.Sprintf("%s answered with fingerprint %s, not the one given.\n"+
			"Do not use it: something other than your hub is answering there.", addr, r.Seen)
	case CheckClaimed:
		return fmt.Sprintf("%s is reachable and its fingerprint matches.\n"+
			"It is claimed: it turned away a key not in its network. (Or no claim token waits: start it again, or run kakel -relay -network-claim.)", addr)
	case CheckUnclaimed:
		return fmt.Sprintf("%s is reachable and its fingerprint matches.\n"+
			"It is unclaimed: it waits for its claim token, given when making the network.", addr)
	case CheckEmpty:
		return fmt.Sprintf("%s is reachable and its fingerprint matches.\n"+
			"It belongs to a network but holds no roster: it takes it back from the first of that network's kakels to reach it.", addr)
	case CheckFailed:
		return fmt.Sprintf("%s is reachable and its fingerprint matches, but the check could not finish: %v.\n"+
			"Try again. If it goes on, read the hub's log.", addr, r.Err)
	}
	return ""
}
