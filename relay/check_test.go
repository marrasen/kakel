//go:build !js

package relay

import (
	"context"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

func TestCheckSaysWhatTheRelayIs(t *testing.T) {
	n := newTestNet(t)
	pin := n.relay.Pin()
	if r := CheckNetworkRelay(ctx(t), n.addr, pin); r.State != CheckUnclaimed {
		t.Errorf("a relay waiting for its token: %v %v", r.State, r.Err)
	}
	if r := CheckNetworkRelay(ctx(t), n.addr, nil); r.State != CheckPortOpen {
		t.Errorf("with no fingerprint: %v %v", r.State, r.Err)
	}
	other := make([]byte, len(pin))
	_, _ = rand.Read(other)
	if r := CheckNetworkRelay(ctx(t), n.addr, other); r.State != CheckNoAnswer || r.State.Fine() {
		t.Errorf("a wrong fingerprint: %v %v", r.State, r.Err)
	}
	// The check left no roster behind: the token still works.
	n.pushed()
	if r := CheckNetworkRelay(ctx(t), n.addr, pin); r.State != CheckClaimed || r.Seen != Fingerprint(pin) {
		t.Errorf("a claimed relay: %v %v", r.State, r.Err)
	}
	// It lost its roster and records but knows its network.
	_ = n.relay.Close()
	for _, f := range []string{RosterFile, RecordsFile} {
		if err := os.Remove(filepath.Join(n.dir, f)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	n.start()
	if r := CheckNetworkRelay(ctx(t), n.addr, pin); r.State != CheckEmpty || !r.State.Fine() {
		t.Errorf("a relay that lost its roster: %v %v", r.State, r.Err)
	}
	// Nothing listens.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := ln.Addr().String()
	_ = ln.Close()
	if r := CheckNetworkRelay(ctx(t), gone, pin); r.State != CheckUnreachable || r.Err == nil {
		t.Errorf("nothing listening: %v %v", r.State, r.Err)
	}
	if r := CheckNetworkRelay(ctx(t), "no-port", pin); r.State != CheckUnreachable {
		t.Errorf("no port: %v", r.State)
	}
}

func TestCheckAnUnownedRelayWithNoToken(t *testing.T) {
	n := newTestNet(t)
	if err := os.Remove(filepath.Join(n.dir, NetworkClaimFile)); err != nil {
		t.Fatal(err)
	}
	if r := CheckNetworkRelay(ctx(t), n.addr, n.relay.Pin()); r.State != CheckClaimed {
		t.Errorf("a relay letting nobody in: %v %v", r.State, r.Err)
	}
}

// TestUsageStepsBringUpARelay follows USAGE.md on a fresh box: start
// the relay, read its port, fingerprint and claim token, check it from
// outside, claim it, check again.
func TestUsageStepsBringUpARelay(t *testing.T) {
	dir := t.TempDir()
	var out lockedBuf
	c, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Main(c, []string{"-relay", "-network-listen", "127.0.0.1:0", "-dir", dir}, dir, &out) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	tokenAt := regexp.MustCompile(`(?m)^    ([a-z2-7]{4}(?:-[a-z2-7]{1,4})+)$`)
	for end := time.Now().Add(10 * time.Second); !tokenAt.MatchString(out.String()); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no claim token printed:\n%s", out.String())
		}
	}
	said := out.String()
	port := regexp.MustCompile(`port (\d+)`).FindStringSubmatch(said)
	fp := regexp.MustCompile(`SHA256:\S+`).FindString(said)
	token := tokenAt.FindStringSubmatch(said)[1]
	if port == nil || fp == "" {
		t.Fatalf("no port or fingerprint printed:\n%s", said)
	}
	addr := net.JoinHostPort("127.0.0.1", port[1])

	check := func(want string, fails bool, args ...string) {
		t.Helper()
		var said lockedBuf
		err := Main(context.Background(), append([]string{"-relay", "-check", addr}, args...), dir, &said)
		if (err != nil) != fails || !strings.Contains(said.String(), want) {
			t.Errorf("-check %v: %v, said:\n%s", args, err, said.String())
		}
	}
	check("unclaimed", false, "-fingerprint", fp)
	check("port is open", false)
	other := make([]byte, 32)
	_, _ = rand.Read(other)
	check("fingerprint is wrong", true, "-fingerprint", Fingerprint(other))
	var bad lockedBuf
	if err := Main(context.Background(), []string{"-relay", "-check", addr, "-fingerprint", "SHA256:nope"}, dir, &bad); err == nil {
		t.Error("a fingerprint with a typing mistake was taken")
	}

	// The kakel making the network gives the token with its first roster.
	pin, err := ParseFingerprint(fp)
	if err != nil {
		t.Fatal(err)
	}
	m := newNetMember(t, network.RoleAdmin)
	roster, err := probeRoster(m.key)
	if err != nil {
		t.Fatal(err)
	}
	cl := &NetworkClient{Addr: addr, Pin: pin, Key: m.key}
	defer cl.Close()
	if _, err := cl.PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{roster}, Claim: token}); err != nil {
		t.Fatalf("the claim token printed did not claim the relay: %v", err)
	}
	check("It is claimed", false, "-fingerprint", fp)

	// Nothing listens there any more.
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	done <- nil
	check("cannot be reached", true, "-fingerprint", fp)
}
