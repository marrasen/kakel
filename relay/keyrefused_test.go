//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"syscall"
	"testing"
)

// KeyRefused tells a relay turning the key away from one that is down
// or not the one pinned.
func TestKeyRefused(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	wrongPin := &NetworkClient{Addr: n.addr, Pin: make([]byte, 32), Key: n.laptop.key}
	defer wrongPin.Close()
	_, pinErr := wrongPin.Rosters(ctx(t), 0)
	if pinErr == nil {
		t.Fatal("a relay answered under another pin")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()
	down := &NetworkClient{Addr: closed, Pin: n.relay.Pin(), Key: n.laptop.key}
	defer down.Close()
	_, dead := down.Rosters(ctx(t), 0)
	if dead == nil {
		t.Fatal("a closed port answered")
	}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"403 refusal", fmt.Errorf("roster: %w", &NetRefusedError{Status: http.StatusForbidden, NetRefused: NetRefused{Why: "not this network's"}}), true},
		{"409 refusal", &NetRefusedError{Status: http.StatusConflict}, false},
		{"answered 403", fmt.Errorf("keys: %w", answered{status: http.StatusForbidden, why: "no"}), true},
		{"answered 404", answered{status: http.StatusNotFound, why: "no"}, false},
		{"bad certificate alert", fmt.Errorf("relay: %w", &net.OpError{Op: "remote error", Err: tls.AlertError(42)}), true},
		{"cut after the handshake", fmt.Errorf("relay: %w", &cutAtSignIn{syscall.ECONNRESET}), true},
		{"plain reset", fmt.Errorf("relay: %w", syscall.ECONNRESET), false},
		{"plain EOF", io.EOF, false},
		{"dial error", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, false},
		{"closed port", dead, false},
		{"mismatched pin", pinErr, false},
		{"deadline", context.DeadlineExceeded, false},
		{"nil", nil, false},
	} {
		if got := KeyRefused(tc.err); got != tc.want {
			t.Errorf("%s: KeyRefused(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
	// A key the relay doesn't know is turned away in the handshake. The
	// alert may be lost to a reset or EOF: either way it reads refused,
	// every time.
	cuts := 0
	for i := range 50 {
		c := &NetworkClient{Addr: n.addr, Pin: n.relay.Pin(), Key: stranger}
		_, err := c.Rosters(ctx(t), 0)
		c.Close()
		if !KeyRefused(err) {
			t.Fatalf("try %d: a stranger's key: KeyRefused(%v) = false", i, err)
		}
		var cut *cutAtSignIn
		if errors.As(err, &cut) {
			cuts++
		}
	}
	t.Logf("%d of 50 refusals came as a cut connection, not the alert", cuts)
}

// cuttingRelay listens as a network relay would, with cut deciding what it
// does with each connection, and is the client pinned to it.
func cuttingRelay(t *testing.T, cut func(raw *net.TCPConn, tc *tls.Conn)) *NetworkClient {
	t.Helper()
	_, sk, _ := ed25519.GenerateKey(rand.Reader)
	cert, err := keyCert(sk)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cert.Certificate[0])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			tc := tls.Server(c, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
				ClientAuth: tls.RequireAnyClientCert, NextProtos: []string{"http/1.1"}})
			cut(c.(*net.TCPConn), tc)
		}
	}()
	_, ck, _ := ed25519.GenerateKey(rand.Reader)
	c := &NetworkClient{Addr: ln.Addr().String(), Pin: sum[:], Key: ck}
	t.Cleanup(c.Close)
	return c
}

// A relay that cuts the connection once the handshake passed, before it
// answers, with a reset and no alert, as the alert may be lost: that
// reads refused. One that cuts it before the handshake ends doesn't:
// that is a relay going down, or not a network relay at all.
func TestACutAfterTheHandshakeIsARefusedKey(t *testing.T) {
	afterHandshake := cuttingRelay(t, func(raw *net.TCPConn, tc *tls.Conn) {
		if tc.Handshake() == nil {
			_ = raw.SetLinger(0)
		}
		_ = raw.Close()
	})
	_, err := afterHandshake.Rosters(ctx(t), 0)
	var cut *cutAtSignIn
	if !errors.As(err, &cut) || !KeyRefused(err) {
		t.Fatalf("a reset after the handshake: %v", err)
	}
	beforeHandshake := cuttingRelay(t, func(raw *net.TCPConn, _ *tls.Conn) {
		_ = raw.SetLinger(0)
		_ = raw.Close()
	})
	if _, err := beforeHandshake.Rosters(ctx(t), 0); err == nil || KeyRefused(err) {
		t.Fatalf("a reset before the handshake: %v", err)
	}
}
