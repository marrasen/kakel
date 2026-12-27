package netmember

import (
	"bytes"
	"slices"

	"github.com/marrasen/kakel/network"
)

// What a version says of kakel on the phones: what each phone may use in its
// browser, its browsers, its PIN, and the hubs that show kakel. A stolen
// computer could let a phone use every computer, pair a browser of its own, or
// tick a hub its thief runs, so each is told.

// kakelNews says what is different in kakel on the phones in now from was.
func kakelNews(was, now *network.Roster, say func(kind NewsKind, fill func(n *News))) {
	other := false
	for _, b := range now.Phones {
		a, had := was.Phone(b.ID)
		if !had || sameJSON(a.Kakel, b.Kakel) {
			// A phone added or removed is told as that.
			continue
		}
		if !a.Kakel.Read() && a.Kakel != nil || !b.Kakel.Read() && b.Kakel != nil {
			other = true
			continue
		}
		phoneKakelNews(was, now, b.ID, a.Kakel, b.Kakel, say)
		if a.Kakel != nil && b.Kakel != nil && (!bytes.Equal(a.Kakel.Unknown, b.Kakel.Unknown) || !bytes.Equal(pinUnknown(a.Kakel), pinUnknown(b.Kakel))) {
			other = true
		}
	}
	other = hubsKakelNews(was, now, say) || other
	if other {
		say(NewsOther, func(*News) {})
	}
}

// pinUnknown is what this kakel doesn't know of k's PIN.
func pinUnknown(k *network.PhoneKakel) []byte {
	if k.PIN == nil {
		return nil
	}
	return k.PIN.Unknown
}

// usePart is the part of k that says which computers it may use.
type usePart struct {
	on      bool
	all     bool
	devices []string
}

func useOf(k *network.PhoneKakel) usePart {
	if k == nil {
		return usePart{}
	}
	return usePart{on: true, all: k.All, devices: k.Devices}
}

func (u usePart) same(v usePart) bool {
	return u.on == v.on && u.all == v.all && slices.Equal(u.devices, v.devices)
}

// pinPart is the part of k that says what PIN it asks for.
func pinPart(k *network.PhoneKakel) []any {
	if k == nil {
		return nil
	}
	if k.PIN == nil {
		return []any{k.NoPIN}
	}
	return []any{k.NoPIN, k.PIN.Hash, k.PIN.Salt, k.PIN.Time, k.PIN.Memory}
}

// samePIN reports whether a and b ask for the same PIN.
func samePIN(a, b *network.PhoneKakel) bool { return sameJSON(pinPart(a), pinPart(b)) }

// phoneKakelNews says what is different in the phone id's entry, a before and
// b after, both read.
func phoneKakelNews(was, now *network.Roster, id string, a, b *network.PhoneKakel, say func(kind NewsKind, fill func(n *News))) {
	// What goes along with a computer or a hub taken off in the same version
	// is told by that, and is only for the log here.
	left := func(device string) bool {
		_, before := was.Device(device)
		_, still := now.Device(device)
		return before && !still
	}
	hubLeft := func(k network.PhoneBrowser) bool {
		i := slices.IndexFunc(was.KakelHubs, func(h network.KakelHub) bool { return h.Read() && h.Addr == k.Hub })
		if i < 0 {
			return false
		}
		in := func(r *network.Roster) bool {
			return slices.ContainsFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == was.KakelHubs[i].Hub })
		}
		return in(was) && !in(now)
	}
	use := b.Clone()
	if ua, ub := useOf(a), useOf(b); !ua.same(ub) {
		follows := ua.on && ub.on && ua.all == ub.all &&
			slices.Equal(slices.DeleteFunc(slices.Clone(ua.devices), left), ub.devices)
		say(NewsPhoneUse, func(n *News) { n.Phones, n.Use, n.Follows = []string{id}, use, follows })
	}
	var in, off []network.PhoneBrowser
	keysOf := func(k *network.PhoneKakel) []network.PhoneBrowser {
		if k == nil {
			return nil
		}
		return k.Keys
	}
	for _, k := range keysOf(a) {
		if !slices.ContainsFunc(keysOf(b), func(x network.PhoneBrowser) bool { return sameJSON(x, k) }) {
			off = append(off, k)
		}
	}
	for _, k := range keysOf(b) {
		if !slices.ContainsFunc(keysOf(a), func(x network.PhoneBrowser) bool { return sameJSON(x, k) }) {
			in = append(in, k)
		}
	}
	if len(in) > 0 {
		say(NewsPhoneBrowsers, func(n *News) { n.Phones, n.Use, n.Browsers = []string{id}, use, in })
	}
	if len(off) > 0 {
		follows := b == nil || !slices.ContainsFunc(off, func(k network.PhoneBrowser) bool { return !k.Read() || !hubLeft(k) })
		say(NewsPhoneBrowsersOff, func(n *News) { n.Phones, n.Use, n.Browsers, n.Follows = []string{id}, use, off, follows })
	}
	// A phone that opens kakel now asks for a PIN, not chosen yet: that
	// is no news of its own.
	if !samePIN(a, b) && (a != nil || b.PIN != nil || b.NoPIN) {
		kind := NewsPhonePIN
		if b != nil && b.NoPIN {
			kind = NewsPhonePINOff
		}
		say(kind, func(n *News) { n.Phones, n.Use, n.Follows = []string{id}, use, b == nil })
	}
}

// tickedIn reports whether r's entry for the hub at address is ticked, and at
// which address.
func tickedIn(r *network.Roster, address string) (network.KakelHub, bool) {
	h, ok := r.KakelHubEntry(address)
	return h, ok && !h.Off
}

// hubsKakelNews says which hubs show kakel on the phones now, and which no
// longer do. It reports whether an entry this kakel can't read changed.
func hubsKakelNews(was, now *network.Roster, say func(kind NewsKind, fill func(n *News))) (other bool) {
	if sameJSON(was.KakelHubs, now.KakelHubs) {
		return false
	}
	relayOf := func(address string) network.Relay {
		for _, r := range []*network.Roster{now, was} {
			if i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == address }); i >= 0 {
				return r.Relays[i]
			}
		}
		return network.Relay{Address: address}
	}
	unread := func(r *network.Roster) []network.KakelHub {
		return slices.DeleteFunc(slices.Clone(r.KakelHubs), network.KakelHub.Read)
	}
	// Entry by entry, not as one JSON: a list that had none is null in JSON,
	// and one left with none an empty list, which aren't alike (#610).
	other = !slices.EqualFunc(unread(was), unread(now), func(a, b network.KakelHub) bool { return sameJSON(a, b) })
	var hubs []string
	for _, r := range []*network.Roster{was, now} {
		for _, h := range r.KakelHubs {
			if h.Read() && !slices.Contains(hubs, h.Hub) {
				hubs = append(hubs, h.Hub)
			}
		}
	}
	for _, address := range hubs {
		a, hadEntry := was.KakelHubEntry(address)
		b, hasEntry := now.KakelHubEntry(address)
		if sameJSON(a, b) && hadEntry == hasEntry {
			continue
		}
		before, after := hadEntry && !a.Off, hasEntry && !b.Off
		rl := relayOf(address)
		switch {
		case after && (!before || a.Addr != b.Addr):
			say(NewsKakelHub, func(n *News) { n.Hub, n.KakelAddr = rl, b.Addr })
		case before && !after:
			in := func(r *network.Roster) bool {
				return slices.ContainsFunc(r.Relays, func(x network.Relay) bool { return x.Address == address })
			}
			say(NewsKakelHubOff, func(n *News) { n.Hub, n.KakelAddr, n.Follows = rl, a.Addr, in(was) && !in(now) })
		case !bytes.Equal(a.Unknown, b.Unknown):
			other = true
		default:
			// Remembered, and still not shown: an address kept, or let go.
			say(NewsKakelHubOff, func(n *News) { n.Hub, n.KakelAddr, n.Follows = rl, a.Addr, true })
		}
	}
	return other
}

// kakelUndone is undone for the news of kakel on the phones.
func (n News) kakelUndone(after *network.Roster) (what string, gone bool) {
	if n.Kind == NewsKakelHub || n.Kind == NewsKakelHubOff {
		h, ticked := tickedIn(after, n.Hub.Address)
		if n.Kind == NewsKakelHubOff {
			return "kakel hub off " + n.Hub.Address, ticked
		}
		return "kakel hub " + n.Hub.Address + " " + n.KakelAddr.String(), !ticked || h.Addr != n.KakelAddr
	}
	id := ""
	if len(n.Phones) > 0 {
		id = n.Phones[0]
	}
	p, in := after.Phone(id)
	if !in {
		return "kakel " + id, false
	}
	has := func(k network.PhoneBrowser) bool {
		return p.Kakel != nil && slices.ContainsFunc(p.Kakel.Keys, func(x network.PhoneBrowser) bool { return sameJSON(x, k) })
	}
	switch n.Kind {
	case NewsPhoneUse:
		return "kakel use " + id, !useOf(p.Kakel).same(useOf(n.Use))
	case NewsPhoneBrowsers:
		return "kakel browsers " + id, slices.ContainsFunc(n.Browsers, func(k network.PhoneBrowser) bool { return !has(k) })
	case NewsPhoneBrowsersOff:
		return "kakel browsers off " + id, slices.ContainsFunc(n.Browsers, has)
	}
	return "kakel pin " + id, !samePIN(p.Kakel, n.Use)
}
