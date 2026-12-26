package network

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Phones on your network (review/phones-plan.md): a phone with the
// stock WireGuard app is a peer of every relay that runs WireGuard, at
// an address of its own in PhonesRange, and opens the services the
// roster's address map puts in ServicesRange. A phone is not a device:
// it holds no device, host or box key, opens no TLS door of a relay and
// never holds the data key.
//
// check() refuses only what must be unique for safety (one ID is one
// member, one WireGuard key is one peer, one phone address is one phone,
// one address and port is one service), because every rule in check()
// binds every later kakel. Everything else is skipped by the readers
// (LivePhones, LivePhoneAddrs, WireGuardRelays) and limited where
// entries are made (netmember).

// The two ranges of the tunnel.
const (
	// PhonesRange holds the phones' own addresses, 10.98.98.1 to .254.
	PhonesRange = "10.98.98.0/24"
	// ServicesRange holds the addresses the phones open. .1 is the
	// relay's own start page and name server; services take .2 to .254.
	ServicesRange = "10.98.99.0/24"
)

// PrivateDNSAt is where Android keeps the Private DNS setting, which
// stops names for phones on that phone. Settings and the relays' start
// page both say it.
const PrivateDNSAt = "Android's Settings › Network & internet › Private DNS"

// The limits readers keep: past them they take the first ones only.
const (
	MostPhones     = 64
	MostPhoneAddrs = 128
)

var (
	phonesNet   = netip.MustParsePrefix(PhonesRange)
	servicesNet = netip.MustParsePrefix(ServicesRange)
)

// RelayWG is a relay's WireGuard: its public key and UDP port, and the
// host a phone dials when the relay's Address names a host phones on
// mobile data can't reach.
type RelayWG struct {
	// Key is the relay's WireGuard public key, 32 bytes. A tunnel names
	// the relay by it, not by its certificate's pin, so replacing the
	// certificate orphans no phone.
	Key []byte `json:"key"`
	// Port is its UDP port, as 51820.
	Port int `json:"port"`
	// Host is the endpoint host the phone dials when the host of the
	// relay's Address is not public (NotPublic). Empty means Address's
	// host.
	Host string `json:"host,omitempty"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`
}

// RelayName is what phones are told the relay rl is called: the first
// label of its host, as picard for picard.example.net, or the whole
// address when the host is an IP. It is never the network's name, which
// is sealed: no relay may learn it.
//
// A hub is called by its first public host, and one with a made-up
// address and no host yet just "hub".
func RelayName(rl Relay) string {
	host := rl.Address
	if MadeUp(host) {
		if rl.Hub == nil || len(rl.Hub.Hosts) == 0 {
			return "hub"
		}
		host = rl.Hub.Hosts[0]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if _, err := netip.ParseAddr(host); err != nil {
		host, _, _ = strings.Cut(host, ".")
	}
	return host
}

// TunnelName is the name the add page gives a relay's tunnel in the
// WireGuard app, made from its name: lower case, a hyphen for each run
// of other characters, at most 15 characters (the app's limit), as
// "picard" for picard. The relay's pages say to turn on a tunnel by it.
func TunnelName(relayName string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(relayName) {
		if b.Len() >= 15 {
			break
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
			dash = false
			continue
		}
		if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if out == "" {
		return "kakel"
	}
	return out
}

// RelayNames is what each relay of r is called, in the roster's order:
// its RelayName, or its whole host when another relay has that name too,
// or its host and port when they share the host. So two relays are never
// called the same, on the add page or on the relays' own pages.
func (r *Roster) RelayNames() []string {
	hosts := make([]string, len(r.Relays))
	out := make([]string, len(r.Relays))
	for i, rl := range r.Relays {
		out[i], hosts[i] = RelayName(rl), rl.Address
		if MadeUp(rl.Address) {
			// The made-up name means nothing to a person.
			hosts[i] = rl.Where()
		} else if h, _, err := net.SplitHostPort(rl.Address); err == nil {
			hosts[i] = h
		}
	}
	for _, longer := range []func(i int) string{
		func(i int) string { return hosts[i] },
		func(i int) string { return r.Relays[i].Where() },
	} {
		seen := map[string]int{}
		for _, n := range out {
			seen[strings.ToLower(n)]++
		}
		for i, n := range out {
			if seen[strings.ToLower(n)] > 1 {
				out[i] = longer(i)
			}
		}
	}
	return out
}

// TunnelNames is the name the add page gives each relay's tunnel in the
// WireGuard app, in the roster's order: TunnelName of its name, with a
// number at the end when an earlier relay has that one.
func (r *Roster) TunnelNames() []string {
	used := map[string]bool{}
	out := make([]string, len(r.Relays))
	for i, n := range r.RelayNames() {
		base := TunnelName(n)
		name := base
		for k := 2; used[name]; k++ {
			end := "-" + strconv.Itoa(k)
			name = strings.TrimRight(base[:min(len(base), 15-len(end))], "-") + end
		}
		used[name] = true
		out[i] = name
	}
	return out
}

// Phone is a phone with the stock WireGuard app.
type Phone struct {
	// ID is NewID(), stable for the phone's life. Its name and who keeps
	// its key are in a sealed record of kind KindPhone with this ID.
	ID string `json:"id"`
	// WireGuard is the phone's X25519 public key, 32 bytes.
	WireGuard []byte `json:"wireguard"`
	// Addr is the phone's own address, in PhonesRange.
	Addr netip.Addr `json:"addr"`
	// Kakel, when not nil, lets the phone open kakel in its browser
	// (phonekakel.go).
	Kakel *PhoneKakel `json:"kakel,omitzero"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`
}

// PhoneAddr is one address the phones open, and where it goes.
type PhoneAddr struct {
	// Addr is the address and port in ServicesRange, as 10.98.99.2:3773.
	// Several ports may share one address.
	Addr netip.AddrPort `json:"addr"`
	// Device is the offering kakel's device ID.
	Device string `json:"device"`
	// Port is the offered port's name, as "T3 Code".
	Port string `json:"port"`
	// Name is the DNS name phones look it up by, as t3.desktop.kakel,
	// when names are on. Empty for none.
	Name string `json:"name,omitempty"`
	// Via are the WireGuard keys of the relays allowed to carry this
	// address. Empty carries it nowhere.
	Via [][]byte `json:"via"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`
}

// SSHGuess guesses whether the entry is SSH, for a relay, which sees only
// the roster: its port in the tunnel is 22, or it is called SSH and
// nothing more, as Share this computer's SSH calls it. It decides only
// how a relay shows the entry and whether it answers a page there. It
// says nothing of what a relay can read: a web page may be called SSH.
// A kakel knows the offered port, and goes by that (netmember.Port.SSH).
func (a PhoneAddr) SSHGuess() bool {
	return a.Addr.Port() == 22 || strings.EqualFold(strings.TrimSpace(a.Port), "SSH")
}

// ReadsData reports whether the device d is given the data key: an
// admin or a server. A device of a role this kakel does not know gets
// neither the data key nor a door of the relay, so a role a later kakel
// adds (as "phone", for kakel on Android) stays closed here until a
// kakel that knows it decides.
func ReadsData(d Device) bool { return d.Role == RoleAdmin || d.Role == RoleServer }

// sameAddr is a in the one form addresses are compared in: unmapped and
// without its zone, so 10.98.99.2, ::ffff:10.98.99.2 and a zoned form
// count as one.
func sameAddr(a netip.Addr) netip.Addr { return a.Unmap().WithZone("") }

// checkPhones is the part of check() for phones: only what must be
// unique.
func (r *Roster) checkPhones() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	wg := map[string]bool{}
	seenKey := func(k []byte) bool {
		if len(k) == 0 {
			return false
		}
		s := string(k)
		if wg[s] {
			return true
		}
		wg[s] = true
		return false
	}
	for _, rl := range r.Relays {
		if rl.WireGuard != nil && seenKey(rl.WireGuard.Key) {
			return bad("one WireGuard key twice")
		}
	}
	ids := map[string]bool{}
	addrs := map[netip.Addr]bool{}
	for _, p := range r.Phones {
		if ids[p.ID] {
			return bad("phone ID twice")
		}
		ids[p.ID] = true
		for _, d := range r.Devices {
			if d.ID == p.ID || IDPrefix(d.ID) == IDPrefix(p.ID) {
				return bad("a phone has a device's ID")
			}
		}
		if seenKey(p.WireGuard) {
			return bad("one WireGuard key twice")
		}
		if p.Addr.IsValid() {
			a := sameAddr(p.Addr)
			if addrs[a] {
				return bad("two phones at one address")
			}
			addrs[a] = true
		}
	}
	at := map[netip.AddrPort]bool{}
	for _, pa := range r.PhoneAddrs {
		if !pa.Addr.IsValid() {
			continue
		}
		a := netip.AddrPortFrom(sameAddr(pa.Addr.Addr()), pa.Addr.Port())
		if at[a] {
			return bad("two entries at one address and port")
		}
		at[a] = true
	}
	return nil
}

// LiveWG reports whether a relay's WireGuard is one readers use: a key
// of 32 bytes and a port in 1 to 65535.
func (w *RelayWG) LiveWG() bool {
	return w != nil && len(w.Key) == 32 && w.Port >= 1 && w.Port <= 65535
}

// WireGuardRelays are the relays that run WireGuard as far as the
// roster says, in its order: every phone is a peer of each.
func (r *Roster) WireGuardRelays() []Relay {
	var out []Relay
	for _, rl := range r.Relays {
		if rl.WireGuard.LiveWG() {
			out = append(out, rl)
		}
	}
	return out
}

// PhoneAddrOK reports whether a is a phone's own address readers take:
// plain IPv4 (no mapped form, no zone) in 10.98.98.1 to .254.
func PhoneAddrOK(a netip.Addr) bool {
	return a.Is4() && phonesNet.Contains(a) && a.As4()[3] != 0 && a.As4()[3] != 255
}

// ServiceAddrOK reports whether a is an address and port a map entry may
// take: plain IPv4 in 10.98.99.2 to .254, on a port other than 0, 53
// (the name server) and 443 (kept for HTTPS later).
func ServiceAddrOK(a netip.AddrPort) bool {
	ip := a.Addr()
	if !ip.Is4() || !servicesNet.Contains(ip) || ip.As4()[3] < 2 || ip.As4()[3] == 255 {
		return false
	}
	switch a.Port() {
	case 0, 53, 443:
		return false
	}
	return true
}

// PhoneNameOK reports whether name is a DNS name a map entry may take:
// lower-case labels of letters, digits and inner hyphens, ending in
// .kakel, at most 253 bytes. Empty is fine: no name.
func PhoneNameOK(name string) bool {
	if name == "" {
		return true
	}
	if len(name) > 253 || !strings.HasSuffix(name, ".kakel") {
		return false
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range []byte(l) {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// PortNameOK reports whether a map entry's port name is one readers take:
// 1 to 64 bytes.
func PortNameOK(name string) bool { return name != "" && len(name) <= 64 }

// LivePhones are the phones readers use, in order: of the first
// MostPhones, each with a valid ID, a 32-byte WireGuard key and an
// address PhoneAddrOK takes. The others are skipped: written by a later
// kakel, or damaged.
func (r *Roster) LivePhones() []Phone {
	var out []Phone
	for _, p := range r.Phones[:min(len(r.Phones), MostPhones)] {
		if ValidID(p.ID) && len(p.WireGuard) == 32 && PhoneAddrOK(p.Addr) {
			out = append(out, p)
		}
	}
	return out
}

// Phone finds a phone by ID, live or not.
func (r *Roster) Phone(id string) (Phone, bool) {
	i := slices.IndexFunc(r.Phones, func(p Phone) bool { return p.ID == id })
	if i < 0 {
		return Phone{}, false
	}
	return r.Phones[i], true
}

// LivePhoneAddrs are the map entries readers use, in order, of the first
// MostPhoneAddrs. An entry is skipped when its address or port isn't one
// ServiceAddrOK takes, its port name isn't one PortNameOK takes, its DNS
// name isn't one PhoneNameOK takes, or its device is not in the roster
// (a dead entry). A DNS name two entries share is taken off both; the
// entries stay. Via keeps only the keys of relays WireGuardRelays lists,
// each once: a key no relay has is ignored, not the entry, and an entry
// left with none is carried nowhere.
//
// The entries returned are copies: changing them changes nothing in r.
func (r *Roster) LivePhoneAddrs() []PhoneAddr {
	var relays [][]byte
	for _, rl := range r.WireGuardRelays() {
		relays = append(relays, rl.WireGuard.Key)
	}
	names := map[string]int{}
	var out []PhoneAddr
	for _, pa := range r.PhoneAddrs[:min(len(r.PhoneAddrs), MostPhoneAddrs)] {
		if !ServiceAddrOK(pa.Addr) || !PortNameOK(pa.Port) || !PhoneNameOK(pa.Name) {
			continue
		}
		if _, ok := r.Device(pa.Device); !ok {
			continue
		}
		c := pa
		c.Via = nil
		for _, k := range pa.Via {
			if slices.ContainsFunc(relays, func(x []byte) bool { return bytes.Equal(x, k) }) &&
				!slices.ContainsFunc(c.Via, func(x []byte) bool { return bytes.Equal(x, k) }) {
				c.Via = append(c.Via, slices.Clone(k))
			}
		}
		c.Unknown = slices.Clone(pa.Unknown)
		if c.Name != "" {
			names[c.Name]++
		}
		out = append(out, c)
	}
	for i := range out {
		if names[out[i].Name] > 1 {
			out[i].Name = ""
		}
	}
	return out
}

// Carries reports whether the map entry a, as LivePhoneAddrs returns it,
// may be carried by the relay whose WireGuard key is key.
func (a PhoneAddr) Carries(key []byte) bool {
	return len(key) == 32 && slices.ContainsFunc(a.Via, func(x []byte) bool { return bytes.Equal(x, key) })
}

// clonePhones deep-copies the phone fields of r into n, for Next.
func (r *Roster) clonePhones(n *Roster) {
	for _, p := range r.Phones {
		p.WireGuard = slices.Clone(p.WireGuard)
		p.Kakel = p.Kakel.clone()
		p.Unknown = slices.Clone(p.Unknown)
		n.Phones = append(n.Phones, p)
	}
	for _, pa := range r.PhoneAddrs {
		via := make([][]byte, 0, len(pa.Via))
		for _, k := range pa.Via {
			via = append(via, slices.Clone(k))
		}
		if pa.Via == nil {
			via = nil
		}
		pa.Via = via
		pa.Unknown = slices.Clone(pa.Unknown)
		n.PhoneAddrs = append(n.PhoneAddrs, pa)
	}
	n.PhoneNames = r.PhoneNames
	r.cloneKakelHubs(n)
}

// cloneWG deep-copies a relay's WireGuard.
func cloneWG(w *RelayWG) *RelayWG {
	if w == nil {
		return nil
	}
	c := *w
	c.Key = slices.Clone(w.Key)
	c.Unknown = slices.Clone(w.Unknown)
	return &c
}

// LookupHost resolves a name for NotPublic. Tests replace it.
var LookupHost = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// lookupWithin caps how long NotPublic waits for a name.
const lookupWithin = 3 * time.Second

// notPublicRanges are ranges no phone on mobile data reaches a relay
// at, beyond what netip names: CGNAT (Tailscale's 100.x), NAT64's
// prefixes (an address there is an IPv4 one behind a translator, maybe
// a private one), IETF protocol assignments, benchmarking, reserved
// (240/4) and the limited broadcast address.
var notPublicRanges = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
}

// notPublicAddr reports whether a is an address phones on mobile data
// can't reach: private, CGNAT, NAT64, reserved, link-local, loopback,
// unspecified, broadcast or multicast.
func notPublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() || !a.IsValid() ||
		slices.ContainsFunc(notPublicRanges, func(p netip.Prefix) bool { return p.Contains(a) })
}

// NotPublic reports whether host, a name or an address (with or without
// a port), is one a phone on mobile data can't reach: an address
// notPublicAddr refuses (private, CGNAT, NAT64, reserved, link-local,
// loopback and the like); a name ending in .local,
// .lan, .home.arpa or .internal, a hub's made-up name (never looked up),
// or of a single label (nas, localhost);
// or a name that resolves, here, to such an address. A name that
// doesn't resolve here is not known to be private, and is false.
func NotPublic(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if PrivateHost(host) {
		return true
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupWithin)
	defer cancel()
	addrs, err := LookupHost(ctx, host)
	if err != nil || len(addrs) == 0 {
		return false
	}
	return slices.ContainsFunc(addrs, notPublicAddr)
}

// PrivateHost is NotPublic for what host, a name or an address with no port,
// says by itself: nothing is looked up.
func PrivateHost(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return true
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return notPublicAddr(a)
	}
	lower := strings.ToLower(host)
	if !strings.Contains(lower, ".") {
		return true
	}
	if MadeUp(host) {
		return true
	}
	for _, s := range []string{".local", ".lan", ".home.arpa", ".internal"} {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return false
}

// HasAddress reports whether host, a name or an address without a port,
// is an address or a name that can be looked up here.
func HasAddress(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupWithin)
	defer cancel()
	addrs, err := LookupHost(ctx, host)
	return err == nil && len(addrs) > 0
}
