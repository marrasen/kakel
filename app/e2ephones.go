//go:build e2e

package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Hooks for the goal of "Phones on your network" (e2e/phones_test.go):
// what the tests can't do as a person would, as their relays and kakels
// are all on one computer.
// POST /phones does one of them:
//
//   - {"op": "home-at", "name": "192.168.1.10"}: the network's first
//     relay's own address taken to have that host; with "name": "", its
//     real address again.
//   - {"op": "probes", "name": "home.phones.test"}: this kakel's own
//     tests of that relay's tunnel go where nothing answers, as behind a
//     router that sends nothing back in; "" ends it. It answers where
//     the tests went since it was asked last.
//   - {"op": "everything-off"}: Everything turned off, as its switch
//     does, for a kakel -serve with no screen to click it on.

// e2eHomeAt is the host the first relay's address is taken to have.
var e2eHomeAt atomic.Pointer[e2eHome]

// e2eHome is a relay's address, and the host it is taken to have.
type e2eHome struct{ addr, host string }

func init() {
	own := phoneHostOf
	phoneHostOf = func(rl network.Relay) string {
		if at := e2eHomeAt.Load(); at != nil && at.addr == rl.Address && at.host != "" {
			return at.host
		}
		return own(rl)
	}
	look := network.LookupHost
	network.LookupHost = func(ctx context.Context, host string) ([]netip.Addr, error) {
		switch {
		case slices.Contains(e2eNames, host):
			return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
		case strings.HasSuffix(host, relay.E2ENames):
			return nil, errors.New("no such name")
		}
		return look(ctx, host)
	}
}

// e2eNames are the public names the tests' relays have: each is looked
// up as a public address, and no other name ending in relay.E2ENames has
// one.
var e2eNames = []string{"home" + relay.E2ENames, "home2" + relay.E2ENames, "picard" + relay.E2ENames}

// e2ePhonesDo is what POST /phones takes.
type e2ePhonesDo struct {
	Op   string `json:"op"`
	Name string `json:"name"`
}

// e2ePhonesRoutes adds POST /phones to mux.
func e2ePhonesRoutes(a *app, mux *http.ServeMux) {
	mux.HandleFunc("POST /phones", func(w http.ResponseWriter, r *http.Request) {
		var do e2ePhonesDo
		if err := json.NewDecoder(r.Body).Decode(&do); err != nil {
			reply(w, nil, err)
			return
		}
		switch do.Op {
		case "everything-off":
			_, err := onApp(a, func() (struct{}, error) { return struct{}{}, a.stopServing() })
			reply(w, nil, err)
		case "probes":
			relay.E2EProbes.Lock()
			went := relay.E2EProbes.Went
			relay.E2EProbes.Drop, relay.E2EProbes.Went = do.Name, nil
			relay.E2EProbes.Unlock()
			reply(w, went, nil)
		case "home-at":
			_, err := onApp(a, func() (struct{}, error) {
				if a.net.m == nil || a.net.roster == nil || len(a.net.roster.Relays) == 0 {
					return struct{}{}, errNotInNetwork
				}
				e2eHomeAt.Store(&e2eHome{a.net.roster.Relays[0].Address, do.Name})
				go a.netRefresh(a.ctx, a.net.m, nil, 0)
				return struct{}{}, nil
			})
			reply(w, nil, err)
		default:
			reply(w, nil, errors.New("POST /phones takes the ops home-at, probes and everything-off"))
		}
	})
}

// e2ePhonesOf fills in the phones and the address map of out from a's
// roster, as the tests read them.
func e2ePhonesOf(a *app, out *e2eNetwork) {
	r, m := a.net.roster, a.net.m
	if r == nil || m == nil {
		return
	}
	bodies := m.Phones()
	seen := a.phonesState()
	for i, p := range r.Phones {
		b := bodies[p.ID]
		out.Phones = append(out.Phones, e2ePhone{Through: seen[i].Through, Handshake: seen[i].Handshake, ID: p.ID, Name: b.Name, Address: p.Addr.String(),
			Key: base64.StdEncoding.EncodeToString(p.WireGuard), KeptBy: b.KeptBy})
	}
	for _, pa := range r.PhoneAddrs {
		e := e2ePhoneAddr{Kakel: pa.Device, Port: pa.Port, Addr: pa.Addr.String(), Name: pa.Name, Via: []string{}}
		for i, rl := range r.Relays {
			if rl.WireGuard.LiveWG() && pa.Carries(rl.WireGuard.Key) {
				e.Via = append(e.Via, r.RelayNames()[i])
			}
		}
		out.PhoneAddrs = append(out.PhoneAddrs, e)
	}
	out.PhoneNames = r.PhoneNames
	if add := a.phoneAddState(); add != nil {
		out.Code = add.Code.Text.Text()
	}
}
