package remote

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/serve"
)

// aKakelServing serves a window at 127.0.0.1 with host key host, letting
// in key alone, and returns its address.
func aKakelServing(t *testing.T, host, key ssh.Signer) string {
	t.Helper()
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey()))) + " a test"
	allowed, err := serve.ParseAllowed([]byte(line), "a test")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := serve.Listen(serve.Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: allowed})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv.Addr()
}

// raceReach is a Reach to a kakel of the network with host key host,
// signing in with key: its LAN addresses direct, and through, standing
// in for the relay, a stream to relayAt.
func raceReach(t *testing.T, host, key ssh.Signer, relayAt string, direct ...string) (Reach, *string, *[]string) {
	t.Helper()
	went := new(string)
	*went = "not told"
	var mu sync.Mutex
	wrong := &[]string{}
	known := filepath.Join(t.TempDir(), "known_windows")
	r := Reach{
		Addr: "net:kakel", Shown: "the server",
		Known: func() (string, error) { return known, nil },
		Through: func(ctx context.Context) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", relayAt)
		},
		Wrong: func(what string) {
			mu.Lock()
			*wrong = append(*wrong, what)
			mu.Unlock()
		},
		Device: &DeviceSignIn{Key: key, HostKey: host.PublicKey(), Direct: direct,
			Went: func(d string) { *went = d }},
	}
	return r, went, wrong
}

// A kakel's LAN address, tried with a head start, wins over the relay.
func TestALANAddressWinsWithItsHeadStart(t *testing.T) {
	host, key := aTestSigner(t), aTestSigner(t)
	at := aKakelServing(t, host, key)
	relayAt := aKakelServing(t, host, key)
	r, went, wrong := raceReach(t, host, key, relayAt, at)
	win, err := ReachWindow(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = win.Close() }()
	if *went != at {
		t.Fatalf("it went by %q, not straight to %s", *went, at)
	}
	if len(*wrong) > 0 {
		t.Fatalf("it said %q", *wrong)
	}
}

// A LAN address is only a hint: whatever answers there with another host
// key is dropped and said so, and the relay, showing the roster's key,
// wins.
func TestALANPeerWithAnotherKeyIsDropped(t *testing.T) {
	host, key := aTestSigner(t), aTestSigner(t)
	impostor := aKakelServing(t, aTestSigner(t), key)
	relayAt := aKakelServing(t, host, key)
	r, went, wrong := raceReach(t, host, key, relayAt, impostor)
	win, err := ReachWindow(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = win.Close() }()
	if *went != "" {
		t.Fatalf("it went by %q, not through the relay", *went)
	}
	if len(*wrong) != 1 || !strings.Contains((*wrong)[0], impostor) || !strings.Contains((*wrong)[0], "dropped") {
		t.Fatalf("the impostor at %s was not said dropped: %q", impostor, *wrong)
	}
}

// A LAN address nobody answers at leaves the relay to win, without the
// whole head start to wait.
func TestADeadLANAddressLeavesTheRelay(t *testing.T) {
	host, key := aTestSigner(t), aTestSigner(t)
	relayAt := aKakelServing(t, host, key)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := l.Addr().String()
	_ = l.Close()
	r, went, _ := raceReach(t, host, key, relayAt, dead)
	r.Device.HeadStart = time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	win, err := ReachWindow(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = win.Close() }()
	if *went != "" {
		t.Fatalf("it went by %q, not through the relay", *went)
	}
}

// With every way failing, the relay's failure is the one said.
func TestEveryWayFailingSaysTheRelays(t *testing.T) {
	host, key := aTestSigner(t), aTestSigner(t)
	impostor := aKakelServing(t, aTestSigner(t), key)
	relayAlso := aKakelServing(t, aTestSigner(t), key)
	r, _, _ := raceReach(t, host, key, relayAlso, impostor)
	_, err := ReachWindow(t.Context(), r)
	if err == nil || !strings.Contains(err.Error(), "host key") {
		t.Fatalf("got %v, not the relay's wrong host key", err)
	}
}

// A kakel starting again listens on the LAN before it is back on the
// relay: its LAN address, refused at first, is tried again while the
// relay still waits, and wins.
func TestALANAddressUpLateStillWins(t *testing.T) {
	host, key := aTestSigner(t), aTestSigner(t)
	// Nothing listens there until the kakel comes up a second later: a port
	// the system hands out to nobody by itself meanwhile.
	at := testport.Local(testport.TCP(t))
	// The relay holds the stream, as it does while the kakel is away
	// from it, and never answers.
	hold, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Close() })
	r, went, _ := raceReach(t, host, key, hold.Addr().String(), at)
	// The LAN address comes up a second after the first try.
	go func() {
		time.Sleep(time.Second)
		line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey()))) + " a test"
		allowed, err := serve.ParseAllowed([]byte(line), "a test")
		if err != nil {
			t.Error(err)
			return
		}
		srv, err := serve.Listen(serve.Config{Addr: at, HostKey: host, Allowed: allowed})
		if err != nil {
			t.Error(err)
			return
		}
		t.Cleanup(func() { _ = srv.Close() })
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	win, err := ReachWindow(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = win.Close() }()
	if *went != at {
		t.Fatalf("it went by %q, not straight to %s once it listened", *went, at)
	}
}
