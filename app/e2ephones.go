//go:build e2e

package app

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// Hooks for the goal of "Phones on your network" (e2e/phones_test.go)
// until the UI that does the same is built: Relays › Add to the network
// and Add a phone… (#413), Phone addresses (#414). POST /phones does
// one of them, signed with this kakel's admin key, from its secrets:
//
//   - {"op": "relays"}: each relay's WireGuard key and port into the
//     roster, each in a version of its own, the endpoint host 127.0.0.1,
//     where the tests' relays listen.
//   - {"op": "addrs", "addrs": [...]}: the address map, each entry's
//     relays by the names /state gives them.
//   - {"op": "phone", "name": "pixel"}: a phone added, answering its ID
//     and the exact text of each relay's code.
//   - {"op": "old"} and {"op": "new"}: this kakel's control sockets
//     opened again without phones=1, as an older kakel opens them, or
//     with it again.
//   - {"op": "everything-off"}: Everything turned off, as its switch
//     does, for a kakel -serve with no screen to click it on.

// e2eOld says this kakel's control sockets leave out phones=1.
var e2eOld atomic.Bool

func init() {
	takesPhones = func() bool { return !e2eOld.Load() }
}

// e2ePhonesDo is what POST /phones takes.
type e2ePhonesDo struct {
	Op    string         `json:"op"`
	Addrs []e2ePhoneAddr `json:"addrs"`
	Name  string         `json:"name"`
}

// e2ePhoneAdded is what {"op": "phone"} answers.
type e2ePhoneAdded struct {
	ID    string         `json:"id"`
	Codes []e2ePhoneCode `json:"codes"`
}

// e2ePhoneCode is one relay's code for a phone: the relay, by name, and
// the code's exact text.
type e2ePhoneCode struct {
	Relay string `json:"relay"`
	Text  string `json:"text"`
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
			name  string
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
			return held{m, admin, a.net.info.Name}, err
		})
		if err != nil {
			reply(w, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		a.net.mu.Lock()
		out, err := e2ePhonesStep(ctx, h.m, h.admin, h.name, do)
		a.net.mu.Unlock()
		if err == nil {
			go a.netRefresh(a.ctx, h.m, nil, 0)
		}
		reply(w, out, err)
	})
}

// e2eRelayName is what /state calls the relay at index i of r: the
// first takes the network's name, the others their address.
func e2eRelayName(r *network.Roster, i int, networkName string) string {
	if i == 0 {
		return networkName
	}
	return r.Relays[i].Address
}

// e2ePhonesStep does do with m, signed with admin.
func e2ePhonesStep(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey, networkName string, do e2ePhonesDo) (any, error) {
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	switch do.Op {
	case "relays":
		for _, rl := range r.Relays {
			c := m.ClientOf(rl)
			info, err := c.WireGuard(ctx)
			c.Close()
			if err != nil {
				return nil, err
			}
			if err := m.SetRelayWireGuard(ctx, admin, rl.Address, network.RelayWG{Key: info.Key, Port: info.Port, Host: "127.0.0.1"}); err != nil {
				return nil, err
			}
		}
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
					if e2eRelayName(r, i, networkName) == name && rl.WireGuard.LiveWG() {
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
	case "phone":
		priv, err := netmember.NewWireGuardKey()
		if err != nil {
			return nil, err
		}
		p, err := m.AddPhone(ctx, admin, do.Name, priv.PublicKey().Bytes())
		if err != nil {
			return nil, err
		}
		if r, err = m.Roster(); err != nil {
			return nil, err
		}
		out := e2ePhoneAdded{ID: p.ID}
		for i, rl := range r.Relays {
			if !rl.WireGuard.LiveWG() {
				continue
			}
			host := rl.WireGuard.Host
			if host == "" {
				host, _, _ = net.SplitHostPort(rl.Address)
			}
			dns := ""
			if r.PhoneNames {
				dns = "DNS = 10.98.99.1\n"
			}
			text := fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s/32\n%sMTU = 1280\n\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = 25\n",
				base64.StdEncoding.EncodeToString(priv.Bytes()), p.Addr, dns, base64.StdEncoding.EncodeToString(rl.WireGuard.Key),
				net.JoinHostPort(host, strconv.Itoa(rl.WireGuard.Port)), network.ServicesRange)
			out.Codes = append(out.Codes, e2ePhoneCode{Relay: e2eRelayName(r, i, networkName), Text: text})
		}
		return out, nil
	}
	return nil, errors.New("POST /phones takes the ops relays, addrs, phone, old, new and everything-off")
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
				e.Via = append(e.Via, e2eRelayName(r, i, out.Name))
			}
		}
		out.PhoneAddrs = append(out.PhoneAddrs, e)
	}
	out.PhoneNames = r.PhoneNames
}
