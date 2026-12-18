package app

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// What Add a phone offers and gives addresses for a phone, it takes back
// when the phone isn't added: a port nobody asked to share stays shared
// with nobody. Only what the page itself made goes. The port is taken off
// this kakel's offers at once. The addresses need a relay and the secrets,
// so those that can't go yet are noted on disk, and go as phoneSweep next
// can.

// phoneForMade is what Add a phone made for the phone, in the network m:
// the port it offered, nil for none, and the addresses it gave.
type phoneForMade struct {
	m     *netmember.Member
	offer *netmember.Port
	addrs []network.PhoneAddr
}

// phoneForLeftFile holds the addresses still to be taken back, in the
// network's folder.
const phoneForLeftFile = "phones-for-left.json"

// errPhoneForLocked says the addresses can't go while the secrets are
// locked.
var errPhoneForLocked = errors.New("your secrets are locked, and the network's admin key is in them")

// phoneAddrsLess is addrs without those less has, by their address, kakel
// and port.
func phoneAddrsLess(addrs, less []network.PhoneAddr) []network.PhoneAddr {
	return slices.DeleteFunc(slices.Clone(addrs), func(pa network.PhoneAddr) bool {
		return slices.ContainsFunc(less, func(o network.PhoneAddr) bool {
			return o.Addr == pa.Addr && o.Device == pa.Device && o.Port == pa.Port
		})
	})
}

// phoneForUndo takes back what add made, as its phone wasn't added. The
// first step can then be gone back to, and something else picked.
func (a *app) phoneForUndo(add *phoneAdding) {
	made := add.made
	add.made, add.forDone = phoneForMade{}, false
	if made.m == nil || a.net.m != made.m || made.offer == nil && len(made.addrs) == 0 {
		return
	}
	a.phoneForTake(made, func(err error) {
		if err == nil {
			return
		}
		a.phoneForLeftIs(append(slices.Clone(a.net.forLeft), made.addrs...))
		says := "couldn't take back yet what the phone was to open, so your phones can still open " + a.phoneForSaid(made.addrs) + ": " + err.Error() +
			". kakel takes it back once your relays answer and your secrets are unlocked"
		if a.net.adding != add {
			a.failed("Couldn't take back what the phone was to open", capital(says)+".")
			return
		}
		if a.net.form == "phone" && a.net.problem != "" {
			says = a.net.problem + " " + capital(says)
		}
		a.netProblem("phone", errors.New(says))
	})
}

// phoneForSaid is addrs in words.
func (a *app) phoneForSaid(addrs []network.PhoneAddr) string {
	var said []string
	for _, pa := range addrs {
		said = append(said, pa.Port+" at "+pa.Addr.String())
	}
	return wordsAnd(said)
}

// phoneForTake takes back made, and then runs done with what kept its
// addresses from going, nil for nothing.
func (a *app) phoneForTake(made phoneForMade, done func(err error)) {
	m := made.m
	var admin ed25519.PrivateKey
	if v := a.secrets; v != nil && !v.Locked() {
		var err error
		if admin, err = a.netAdminKeyBy(v.SecretUnasked); err != nil {
			log.Printf("network: take back what a phone was to open: %v", err)
		}
	}
	const busy = "Taking back what the phone was to open…"
	a.net.busy = busy
	var own []netmember.Port
	var offErr error
	took := false
	shut := a.net.ports.shut.Load()
	a.netStep(func(ctx context.Context) error {
		if made.offer != nil {
			if own, offErr = m.OwnPorts(); offErr == nil {
				n := len(own)
				own = slices.DeleteFunc(own, func(p netmember.Port) bool { return p == *made.offer })
				if took = len(own) != n; took {
					_, offErr = m.OfferPorts(own, shut)
				}
			}
		}
		if len(made.addrs) == 0 {
			return nil
		}
		if admin == nil {
			return errPhoneForLocked
		}
		return phoneAddrsOff(ctx, m, admin, made.addrs)
	}, func(err error) {
		if a.net.busy == busy {
			a.net.busy = ""
		}
		if a.net.m != m {
			return
		}
		switch {
		case offErr != nil:
			a.failed("Couldn't stop offering "+made.offer.Name, capital(offErr.Error())+". Take it away under Ports this kakel offers.")
		case took:
			a.netOwnStore(&own)
			log.Printf("network: this kakel no longer offers %s at %s: the phone it was for wasn't added", made.offer.Name, made.offer.Where())
		}
		a.phoneRosterNow(m)
		if err == nil && len(made.addrs) > 0 {
			log.Printf("network: phones no longer reach %s: the phone it was for wasn't added", a.phoneForSaid(made.addrs))
		}
		done(err)
		go a.netRefresh(a.net.ctx, m, nil, 0)
	})
	a.showNetwork()
}

// phoneAddrsOff takes addrs out of the network's map, whatever else
// another kakel changes in it meanwhile.
func phoneAddrsOff(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey, addrs []network.PhoneAddr) error {
	var err error
	for range 4 {
		r, rerr := m.Roster()
		if rerr != nil {
			return rerr
		}
		// Changed meanwhile: the newest map is here by now.
		if err = m.SetPhoneAddrs(ctx, admin, r.PhoneAddrs, phoneAddrsLess(r.PhoneAddrs, addrs)); !errors.Is(err, netmember.ErrPhoneAddrsChanged) {
			return err
		}
	}
	return err
}

// phoneForSweep takes back the addresses phoneForUndo couldn't, when
// phoneSweep finds that every relay answers and the secrets are open.
func (a *app) phoneForSweep(m *netmember.Member) {
	a.phoneForTake(phoneForMade{m: m, addrs: a.net.forLeft}, func(err error) {
		if err != nil {
			log.Printf("network: take back what a phone was to open, tried again at the next sync: %v", err)
			return
		}
		a.phoneForLeftIs(nil)
	})
}

// phoneForLeftIs makes addrs the addresses still to be taken back, on
// disk too.
func (a *app) phoneForLeftIs(addrs []network.PhoneAddr) {
	was := a.net.forLeft
	a.net.forLeft = addrs
	if len(was) == 0 && len(addrs) == 0 || a.net.m == nil {
		return
	}
	path := filepath.Join(a.net.m.Dir, phoneForLeftFile)
	var err error
	if len(addrs) == 0 {
		err = os.Remove(path)
	} else {
		var b []byte
		if b, err = json.Marshal(addrs); err == nil {
			err = netmember.WriteWhole(path, b)
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("network: note the phone addresses to take back: %v", err)
	}
}

// readPhoneForLeft is what phoneForLeftIs kept on disk.
func readPhoneForLeft(m *netmember.Member) []network.PhoneAddr {
	b, err := os.ReadFile(filepath.Join(m.Dir, phoneForLeftFile))
	var out []network.PhoneAddr
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("network: the phone addresses to take back can't be read: %v", err)
		return nil
	}
	return out
}
