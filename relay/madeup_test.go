//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A hub's made-up address names it in the roster and is never dialled:
// a client of it with no way over UDP refuses before any lookup, through
// its own dial, a proxy, or the dial from this machine.
func TestMadeUpAddressIsNeverDialled(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	addr := network.HubAddress()
	var dialled, proxied atomic.Int32
	for _, c := range []*NetworkClient{
		{Addr: addr, Pin: make([]byte, 32), Key: key},
		{Addr: addr, Pin: make([]byte, 32), Key: key, Dial: func(context.Context, string, string) (net.Conn, error) {
			dialled.Add(1)
			return nil, errors.New("dialled")
		}},
		{Addr: addr, Pin: make([]byte, 32), Key: key, Proxy: func(*http.Request) (*url.URL, error) {
			proxied.Add(1)
			return url.Parse("http://127.0.0.1:1")
		}},
	} {
		_, err := c.Rosters(ctx(t), 0)
		c.Close()
		if !errors.Is(err, ErrMadeUpAddress) {
			t.Errorf("the made-up address gave %v", err)
		}
		if err != nil && strings.Contains(err.Error(), ".invalid") {
			t.Errorf("the error shows the made-up name: %v", err)
		}
	}
	if dialled.Load() != 0 || proxied.Load() != 0 {
		t.Errorf("dialled %d times, through the proxy %d", dialled.Load(), proxied.Load())
	}
}

// A hub with TCP and a made-up address races UDP alone: its TCP is never
// tried at the made-up name.
func TestMadeUpAddressRacesNoTCP(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	var dialled atomic.Int32
	c := &NetworkClient{Addr: network.HubAddress(), Pin: make([]byte, 32), Key: key,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			dialled.Add(1)
			return nil, errors.New("dialled")
		},
		Hub: &HubWay{Addr: "127.0.0.1:1", Door: NewDoorKey(), TCP: true, TCPFirst: true}}
	defer c.Close()
	tctx, cancel := context.WithTimeout(ctx(t), dialWithin/4)
	defer cancel()
	if _, err := c.Rosters(tctx, 0); err == nil {
		t.Fatal("reached nothing, and said it did")
	}
	if dialled.Load() != 0 {
		t.Errorf("TCP dialled %d times at the made-up name", dialled.Load())
	}
}
