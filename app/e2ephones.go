//go:build e2e

package app

import (
	"context"
	"crypto/ed25519"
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
// are all on one computer, and Phone addresses until #414 builds it.
// POST /phones does one of them:
//
//   - {"op": "addrs", "addrs": [...]}: the address map, each entry's
//     relays by the names /state gives them, signed with this kakel's
//     admin key, from its secrets (#414).
//   - {"op": "home-at", "name": "192.168.1.10"}: the network's first
//     relay's own address taken to have that host; with "name": "", its
//     real address again.
//   - {"op": "probes", "name": "home.phones.test"}: this kakel's own
//     tests of that relay's tunnel go where nothing answers, as behind a
//     router that sends nothing back in; "" ends it. It answers where
//     the tests went since it was asked last.
//   - {"op": "old"} and {"op": "new"}: this kakel's control sockets
//     opened again without phones=1, as an older kakel opens them, or
//     with it again.
//   - {"op": "everything-off"}: Everything turned off, as its switch
//     does, for a kakel -serve with no screen to click it on.

// e2eOld says this kakel's control sockets leave out phones=1.
var e2eOld atomic.Bool

// e2eHomeAt is the host the first relay's address is taken to have.
var e2eHomeAt atomic.Pointer[e2eHome]

// e2eHome is a relay's address, and the host it is taken to have.
type e2eHome struct{ addr, host string }

func init() {
	takesPhones = func() bool { return !e2eOld.Load() }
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
	Op    string         `json:"op"`
	Addrs []e2ePhoneAddr `json:"addrs"`
	Name  string         `json:"name"`
}

// e2ePhonesRoutes adds POST /phones to mux.
func e2ePhonesRoutes(a *app, mux *http.ServeMux) {
	mux.HandleFunc("POST /phones", func(w http.ResponseWriter, r *http.Request) {
		var do e2ePhonesDo
		if err := json.NewDecoder(r.Body).Decode(&do); err != nil {
			reply(w, nil, err)
			return
		}
		if do.Op == "everything-off" {
			_, err := onApp(a, func() (struct{}, error) { return struct{}{}, a.stopServing() })
			reply(w, nil, err)
			return
		}
		if do.Op == "probes" {
			relay.E2EProbes.Lock()
			went := relay.E2EProbes.Went
			relay.E2EProbes.Drop, relay.E2EProbes.Went = do.Name, nil
			relay.E2EProbes.Unlock()
			reply(w, went, nil)
			return
		}
		if do.Op == "old" || do.Op == "new" {
			_, err := onApp(a, func() (struct{}, error) {
				e2eOld.Store(do.Op == "old")
				m := a.net.m
				if m == nil {
					return struct{}{}, errNotInNetwork
				}
				for addr, st := range a.net.stays {
					st.cancel()
					delete(a.net.stays, addr)
				}
				a.netStays(m)
				return struct{}{}, nil
			})
			reply(w, nil, err)
			return
		}
		type held struct {
			m     *netmember.Member
			admin ed25519.PrivateKey
		}
		h, err := onApp(a, func() (held, error) {
			m := a.net.m
			if m == nil || !m.Joined() {
				return held{}, errNotInNetwork
			}
			v, err := a.vault()
			if err != nil {
				return held{}, err
			}
			if v.Locked() {
				if err := v.Unlock(a.ring.Signers()); err != nil {
					return held{}, err
				}
			}
			admin, err := a.netAdminKey(v)
			return held{m, admin}, err
		})
		if err != nil {
			reply(w, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		a.net.mu.Lock()
		out, err := e2ePhonesStep(ctx, h.m, h.admin, do)
		a.net.mu.Unlock()
		if err == nil {
			go a.netRefresh(a.ctx, h.m, nil, 0)
		}
		reply(w, out, err)
	})
}

// e2ePhonesStep does do with m, signed with admin.
func e2ePhonesStep(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey, do e2ePhonesDo) (any, error) {
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	switch do.Op {
	case "home-at":
		e2eHomeAt.Store(&e2eHome{r.Relays[0].Address, do.Name})
		return struct{}{}, nil
	case "addrs":
		var addrs []network.PhoneAddr
		for _, a := range do.Addrs {
			at, err := netip.ParseAddrPort(a.Addr)
			if err != nil {
				return nil, err
			}
			pa := network.PhoneAddr{Addr: at, Device: a.Kakel, Port: a.Port, Name: a.Name, Via: [][]byte{}}
			for _, name := range a.Via {
				found := false
				for i, rl := range r.Relays {
					if r.RelayNames()[i] == name && rl.WireGuard.LiveWG() {
						pa.Via, found = append(pa.Via, rl.WireGuard.Key), true
					}
				}
				if !found {
					return nil, fmt.Errorf("no relay called %s runs WireGuard in the roster", name)
				}
			}
			addrs = append(addrs, pa)
		}
		return struct{}{}, m.SetPhoneAddrs(ctx, admin, r.PhoneAddrs, addrs)
	}
	return nil, errors.New("POST /phones takes the ops addrs, home-at, probes, old, new and everything-off")
}

// e2ePhonesOf fills in the phones and the address map of out from a's
// roster, as the tests read them.
func e2ePhonesOf(a *app, out *e2eNetwork) {
	r, m := a.net.roster, a.net.m
	if r == nil || m == nil {
		return
	}
	bodies := m.Phones()
	for _, p := range r.Phones {
		b := bodies[p.ID]
		out.Phones = append(out.Phones, e2ePhone{ID: p.ID, Name: b.Name, Address: p.Addr.String(),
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
