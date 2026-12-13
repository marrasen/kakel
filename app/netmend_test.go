package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/marrasen/kakel/relay"
)

// A relay is given the roster back only when it answered and turned
// this kakel away: never when it couldn't be reached, so a dead relay
// holds no lock for a dial that can't succeed.
func TestOnlyARelayThatRefusedIsMended(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &relay.NetworkClient{Addr: addr, Pin: make([]byte, 32), Key: key}
	defer c.Close()
	_, dead := c.Rosters(t.Context(), 0)
	if dead == nil {
		t.Fatal("a closed port answered")
	}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{dead, false},
		{fmt.Errorf("the relay: %w", context.DeadlineExceeded), false},
		{nil, false},
		{&net.OpError{Op: "remote error", Err: errors.New("tls: bad certificate")}, true},
		{fmt.Errorf("control: %w", &relay.NetRefusedError{Status: 403, Why: "this key is not one of this network's"}), true},
	} {
		if got := netMendWorth(tc.err); got != tc.want {
			t.Errorf("netMendWorth(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
