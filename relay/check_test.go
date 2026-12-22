//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

func TestCheckSaysWhatTheRelayIs(t *testing.T) {
	n := newTestNet(t)
	pin := n.relay.Pin()
	if r := CheckNetworkRelay(ctx(t), n.addr, pin); r.State != CheckUnclaimed {
		t.Errorf("a hub waiting for its token: %v %v", r.State, r.Err)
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
		t.Errorf("a claimed hub: %v %v", r.State, r.Err)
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
		t.Errorf("a hub that lost its roster: %v %v", r.State, r.Err)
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
		t.Errorf("a hub letting nobody in: %v %v", r.State, r.Err)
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
		t.Fatalf("the claim token printed did not claim the hub: %v", err)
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

// fakeRelay is a TLS server with the certificate pin names, answering
// to any name, whose answers the test picks.
func fakeRelay(t *testing.T, h http.HandlerFunc) (addr string, pin []byte) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := keyCert(key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cert.Certificate[0])
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{MinVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAnyClientCert, NextProtos: []string{"http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String(), sum[:]
}

// lostAlert is a connection on which a TLS alert is lost when the caller has
// already sent more, as on Windows: the close is a reset then.
type lostAlert struct {
	net.Conn
	refused atomic.Bool
	resets  *atomic.Int64
}

func (c *lostAlert) Write(p []byte) (int, error) {
	if c.refused.Load() {
		_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if n, _ := c.Read(make([]byte, 1)); n > 0 {
			c.resets.Add(1)
			_ = c.Conn.(*net.TCPConn).SetLinger(0)
			_ = c.Close()
			return 0, net.ErrClosed
		}
	}
	return c.Conn.Write(p)
}

// A relay that turns the key away while the request is coming in closes with a
// reset. The check still says that the relay is claimed.
func TestCheckSaysClaimedWhenTheAlertIsLost(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := keyCert(key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cert.Certificate[0])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var resets atomic.Int64
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				c := &lostAlert{Conn: conn, resets: &resets}
				cfg := kakelsOnly(func(ed25519.PublicKey) bool { c.refused.Store(true); return false })
				cfg.Certificates, cfg.NextProtos = []tls.Certificate{cert}, []string{"http/1.1"}
				_ = tls.Server(c, cfg).HandshakeContext(context.Background())
				_ = c.Close()
			}()
		}
	}()
	// The request may come in with the end of the handshake, and is read with
	// it then: no alert is lost, so check again.
	for i := 0; resets.Load() == 0; i++ {
		if i == 50 {
			t.Fatal("no alert was lost, so the test shows nothing")
		}
		if r := CheckNetworkRelay(ctx(t), ln.Addr().String(), sum[:]); r.State != CheckClaimed {
			t.Fatalf("it says %v: %v", r.State, r.Err)
		}
	}
}

func TestCheckSaysClaimedOnlyWhenTurnedAway(t *testing.T) {
	refuse := func(status int, why string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(NetRefused{Why: why})
		}
	}
	drop := func(w http.ResponseWriter, r *http.Request) {
		c, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = c.Close()
		}
	}
	// pull answers the roster pull, push the first roster.
	split := func(pull, push http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				pull(w, r)
				return
			}
			push(w, r)
		}
	}
	empty := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}
	for _, c := range []struct {
		name string
		h    http.HandlerFunc
		want CheckState
	}{
		{"a 403 to the pull", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", http.StatusForbidden) }, CheckClaimed},
		{"a 503 to the pull", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "busy", http.StatusServiceUnavailable) }, CheckFailed},
		{"a 429 to the pull", refuse(http.StatusTooManyRequests, "slow down"), CheckFailed},
		{"the pull dropped", drop, CheckFailed},
		{"a garbled pull", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) }, CheckFailed},
		{"a 429 to the push", split(empty, refuse(http.StatusTooManyRequests, "slow down")), CheckFailed},
		{"a 503 to the push", split(empty, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "busy", http.StatusServiceUnavailable)
		}), CheckFailed},
		{"a 400 to the push", split(empty, refuse(http.StatusBadRequest, "garbled")), CheckFailed},
		{"a 409 to the push", split(empty, refuse(http.StatusConflict, "behind")), CheckFailed},
		{"the push dropped", split(empty, drop), CheckFailed},
		{"the push taken", split(empty, empty), CheckFailed},
		{"a claim token wanted", split(empty, refuse(http.StatusForbidden, claimRefused)), CheckUnclaimed},
		// An older hub says relay, and a new hub must still read as unclaimed.
		{"a claim token wanted, in an older hub's words", split(empty, refuse(http.StatusForbidden,
			"a new relay takes its first roster with the claim token it printed; kakel -relay -network-claim prints a new one")), CheckUnclaimed},
		{"a claim token wanted, in the words of a build between", split(empty, refuse(http.StatusForbidden, claimRefusedHub)), CheckUnclaimed},
		{"a hub's claim token wanted", split(empty, refuse(http.StatusForbidden, hubClaimRefused)), CheckUnclaimed},
		{"another 403 to the push", split(empty, refuse(http.StatusForbidden, "not yours")), CheckEmpty},
	} {
		addr, pin := fakeRelay(t, c.h)
		r := CheckNetworkRelay(ctx(t), addr, pin)
		if r.State != c.want {
			t.Errorf("%s: %v %v, want %v", c.name, r.State, r.Err, c.want)
		}
		if r.State == CheckFailed && (r.State.Fine() || r.Err == nil || !strings.Contains(r.Say(addr), "could not finish")) {
			t.Errorf("%s: a failed check: fine %v, err %v, said %q", c.name, r.State.Fine(), r.Err, r.Say(addr))
		}
	}
}

func TestCheckFindsAnotherServer(t *testing.T) {
	addr, _ := fakeRelay(t, func(w http.ResponseWriter, r *http.Request) {})
	pin := make([]byte, 32)
	_, _ = rand.Read(pin)
	r := CheckNetworkRelay(ctx(t), addr, pin)
	if r.State != CheckOtherPin || r.State.Fine() || r.Seen == "" || !strings.Contains(r.Say(addr), r.Seen) {
		t.Errorf("a web server answering every name: %v %q %v", r.State, r.Seen, r.Err)
	}
	// Something that speaks first, as an SSH server, is no relay.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n"))
			_ = c.Close()
		}
	}()
	r = CheckNetworkRelay(ctx(t), ln.Addr().String(), pin)
	if r.State != CheckNoAnswer || !strings.Contains(r.Say(ln.Addr().String()), "did not answer as a kakel hub") {
		t.Errorf("an SSH server: %v %v", r.State, r.Err)
	}
}

// The claim refusal keeps an older kakel's words on the wire, and says
// hub to a person.
func TestClaimRefusedSaysHub(t *testing.T) {
	err := &NetRefusedError{Status: http.StatusForbidden, Why: claimRefused}
	if said := err.Error(); strings.Contains(said, "relay takes") || !strings.Contains(said, "a new hub takes its first roster") {
		t.Errorf("said %q", said)
	}
	if !strings.Contains(claimRefused, "a new relay takes its first roster") {
		t.Errorf("the words on the wire changed: %q", claimRefused)
	}
}
