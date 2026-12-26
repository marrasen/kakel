package netmember

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"

	"github.com/marrasen/kakel/network"
)

// What a version says of the phones' addresses, and of all else that is
// neither a computer, a hub nor a phone. A stolen computer may point an address
// at itself, and the phone's user would type a password into it.

// addrKey tells the addresses phones open apart: by where a phone goes. One
// that is broken has only what it says of itself.
func addrKey(a network.PhoneAddr) string {
	if !a.Addr.IsValid() {
		return fmt.Sprintf("none %q %q %q", a.Device, a.Port, a.Name)
	}
	return netip.AddrPortFrom(a.Addr.Addr().Unmap().WithZone(""), a.Addr.Port()).String()
}

// addrOf is the address of r with key.
func addrOf(r *network.Roster, key string) (network.PhoneAddr, bool) {
	for _, a := range r.PhoneAddrs {
		if addrKey(a) == key {
			return a, true
		}
	}
	return network.PhoneAddr{}, false
}

// addrsOf are the addresses of r by their key, the first of each.
func addrsOf(r *network.Roster) map[string]network.PhoneAddr {
	all := make(map[string]network.PhoneAddr, len(r.PhoneAddrs))
	for _, a := range r.PhoneAddrs {
		key := addrKey(a)
		if _, had := all[key]; !had {
			all[key] = a
		}
	}
	return all
}

// addrsNews says what is different in the addresses of now from was. who says
// each with its signer.
func addrsNews(was, now *network.Roster, hubs bool, say func(kind NewsKind, fill func(n *News))) {
	var in, off, changed, before, carried, carriedWas []network.PhoneAddr
	// There can be thousands: they are looked up, not searched.
	old, fresh := addrsOf(was), addrsOf(now)
	for _, a := range was.PhoneAddrs {
		b, still := fresh[addrKey(a)]
		switch {
		case !still:
			off = append(off, a)
		case samePhoneAddr(a, b):
		case hubs && viaFollows(was, now, a, b):
			carried, carriedWas = append(carried, b), append(carriedWas, a)
		default:
			changed, before = append(changed, b), append(before, a)
		}
	}
	for _, a := range now.PhoneAddrs {
		if _, had := old[addrKey(a)]; !had {
			in = append(in, a)
		}
	}
	for _, x := range []struct {
		kind      NewsKind
		now, was  []network.PhoneAddr
		alongside bool
	}{{NewsAddrs, in, nil, false}, {NewsAddrsOff, off, nil, false}, {NewsAddrsChanged, changed, before, false}, {NewsAddrsChanged, carried, carriedWas, true}} {
		if len(x.now) > 0 {
			say(x.kind, func(n *News) { n.Addrs, n.AddrsWas, n.Follows = x.now, x.was, x.alongside })
		}
	}
	switch {
	case now.PhoneNames && !was.PhoneNames:
		say(NewsNames, func(*News) {})
	case was.PhoneNames && !now.PhoneNames:
		say(NewsNamesOff, func(*News) {})
	}
}

// viaFollows reports whether a and b, one address before and after, differ
// only in that a hub or relay that went, or has another key now, doesn't carry
// it any more, or under its new key.
func viaFollows(was, now *network.Roster, a, b network.PhoneAddr) bool {
	via := b.Via
	b.Via = a.Via
	if !samePhoneAddr(a, b) {
		return false
	}
	keys := func(r *network.Roster) func(k []byte) bool {
		return func(k []byte) bool {
			return slices.ContainsFunc(r.Relays, func(rl network.Relay) bool { return rl.WireGuard != nil && bytes.Equal(rl.WireGuard.Key, k) })
		}
	}
	had, has := keys(was), keys(now)
	left := 0
	for _, k := range a.Via {
		if !slices.ContainsFunc(via, func(v []byte) bool { return bytes.Equal(v, k) }) {
			if has(k) {
				return false
			}
			left++
		}
	}
	for _, k := range via {
		if !slices.ContainsFunc(a.Via, func(v []byte) bool { return bytes.Equal(v, k) }) {
			if had(k) || left == 0 {
				return false
			}
			left--
		}
	}
	return true
}

// secretsNews says who may open the synced secrets now, and who may not any
// more. One that came to the network with them, or left it, is told by that too:
// what leaves with it is no news of its own. old and fresh are the IDs of a
// kakel that replaced its keys.
func secretsNews(was, now *network.Roster, old, fresh string, say func(kind NewsKind, fill func(n *News))) {
	if was.Secrets == nil && now.Secrets == nil {
		return
	}
	line := func(r *network.Roster, id string) network.Device {
		d, _ := r.Device(id)
		d.ID = id
		return d
	}
	after, before := now.Secrets, was.Secrets
	if after != nil {
		for _, rd := range after.Readers {
			had, in := before.Reader(rd.Device)
			if _, kept := before.Reader(old); rd.Device == fresh && fresh != "" && kept || in && bytes.Equal(had.Vault.Key, rd.Vault.Key) {
				continue
			}
			say(NewsSecrets, func(n *News) { n.Device, n.Vault = line(now, rd.Device), rd.Vault.Key })
		}
	}
	if before != nil {
		for _, rd := range before.Readers {
			_, left := now.Device(rd.Device)
			if _, in := after.Reader(rd.Device); !in && left {
				say(NewsSecretsOff, func(n *News) { n.Device, n.Vault = line(now, rd.Device), rd.Vault.Key })
			}
		}
	}
}

// secretsKnown reports whether a and b, the part about the secrets before and
// after, have the same of what this kakel doesn't know.
func secretsKnown(a, b *network.Secrets) bool {
	unknown := func(s *network.Secrets, device string) []byte {
		if device == "" {
			if s == nil {
				return nil
			}
			return s.Unknown
		}
		r, _ := s.Reader(device)
		return r.Unknown
	}
	if !bytes.Equal(unknown(a, ""), unknown(b, "")) {
		return false
	}
	for _, s := range []*network.Secrets{a, b} {
		if s == nil {
			continue
		}
		for _, r := range s.Readers {
			if !bytes.Equal(unknown(a, r.Device), unknown(b, r.Device)) {
				return false
			}
		}
	}
	return true
}

// otherNews says what is different in now from was that no other news has: a
// computer's own line, the recovery sheet, and what this kakel doesn't know.
func otherNews(was, now *network.Roster, say func(kind NewsKind, fill func(n *News))) {
	for _, d := range now.Devices {
		old, had := was.Device(d.ID)
		if !had || sameJSON(old, d) {
			continue
		}
		tied := old
		tied.Admin = d.Admin
		// A laptop from before keys were tied ties its own.
		ties := len(old.Admin) == 0 && was.IsAdminKey(d.Admin) && sameJSON(tied, d)
		say(NewsLine, func(n *News) { n.Device, n.Follows = d, ties })
	}
	for _, k := range was.LooseKeys() {
		if !now.IsAdminKey(k) {
			say(NewsAdminKeyOff, func(n *News) { n.Key = k })
		}
	}
	if !bytes.Equal(was.RecoveryKey, now.RecoveryKey) || !bytes.Equal(was.RecoveryBoxKey, now.RecoveryBoxKey) {
		say(NewsSheet, func(*News) {})
	}
	if !bytes.Equal(was.Unknown, now.Unknown) || !secretsKnown(was.Secrets, now.Secrets) {
		say(NewsOther, func(*News) {})
	}
}

// samePhone reports whether a and b, one phone before and after, are the same
// in full, what it may use in its browser aside (kakelNews). Its tunnel address
// is in its codes, as its key is.
func samePhone(a, b network.Phone) bool {
	a.Kakel, b.Kakel = nil, nil
	return sameJSON(a, b)
}

func sameJSON(a, b any) bool {
	x, xerr := json.Marshal(a)
	y, yerr := json.Marshal(b)
	return xerr == nil && yerr == nil && bytes.Equal(x, y)
}
