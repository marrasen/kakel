//go:build e2e

package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/netmember"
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
//   - {"op": "page-later", "name": "16m"}: the clocks that time how long
//     a phone's browser was out of sight (pageRemembers), and the waits
//     after wrong PINs (netmember.E2ELater), run that much ahead of this
//     computer's, as after that long a wait. The test of the goal of
//     "kakel on the phone" proves the PIN is asked again with it, and
//     reaches the lock after ten wrong PINs, where the time really waited
//     would be too long a test.
//   - {"op": "page-door"}: what the door of kakel's page remembers of
//     each browser that gave its PIN, as lines: its connections, each in
//     sight or not, and how long it has been out of sight by the clock
//     page-later moves.

// e2eHomeAt is the host the first relay's address is taken to have.
var e2eHomeAt atomic.Pointer[e2eHome]

// e2ePageLater is how far ahead of this computer's clocks the page's door
// runs, as POST /phones's page-later sets it.
var e2ePageLater atomic.Int64

// e2ePageClock has a's page door run e2ePageLater ahead. It is set as kakel
// starts, before any phone comes.
func e2ePageClock(a *app) {
	a.net.page.now = func() pageStamp { return stampAt(time.Now().Add(time.Duration(e2ePageLater.Load()))) }
}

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
		case "page-later":
			d, err := time.ParseDuration(do.Name)
			if err == nil {
				e2ePageLater.Store(int64(d))
				netmember.E2ELater.Store(int64(d))
			}
			reply(w, nil, err)
		case "page-door":
			reply(w, a.net.page.e2eSays(), nil)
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
			reply(w, nil, errors.New("POST /phones takes the ops home-at, probes, page-later and everything-off"))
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
		// The last step of a phone that opens kakel shows the browser's
		// code, kakel's page with the pairing secret, where Code holds the
		// start page's link.
		if add.Pair != nil && add.Pair.Text.Text() != "" {
			out.Code = add.Pair.Text.Text()
		}
	}
}

// e2eSays is what g remembers of each browser that gave its PIN, as lines.
func (g *pageDoor) e2eSays() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock()
	out := []string{fmt.Sprintf("watching %v, %d connections in", g.watching, len(g.in))}
	for b, t := range g.took {
		away := "in sight"
		if t.away != nil {
			away = "out of sight for " + now.mono.Sub(t.away.mono).Round(time.Second).String()
		}
		sights := []bool{}
		for _, in := range t.conns {
			sights = append(sights, in)
		}
		out = append(out, fmt.Sprintf("phone %s…: %s, connections in sight %v", network.IDPrefix(b.phone), away, sights))
	}
	return out
}
