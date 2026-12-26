package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/marrasen/kakel/internal/unhurried"
)

// kakel on the phone (review/phone-kakel-plan.md): a phone may open kakel
// in its browser, through a hub the user ticked, and use the computers
// its entry names. This file holds what the roster says of it.
//
// A phone stays no device. Its browser's keys are for the one door this
// opens, and no other door reads them; it never gets the data key.
//
// As for phones (phones.go), check() refuses nothing here: every rule in
// check() binds every later kakel. An entry a reader doesn't understand,
// or that is malformed, is skipped alone by the readers (PhoneKakelOf,
// LiveKakelHubs), never the whole roster. Even one of the wrong JSON type
// is kept as it came (see the UnmarshalJSON methods) and signed on.

// KakelRange holds the hubs' own addresses for the page, 10.98.100.1 to
// .254. Each ticked hub has one of its own, so that to the phone's browser
// no two hubs are one site.
//
// It is beside PhonesRange and ServicesRange, inside the range the hub's
// name server keeps outside names from pointing into (wgTunnel in
// relay/wgdns.go).
const KakelRange = "10.98.100.0/24"

var kakelNet = netip.MustParsePrefix(KakelRange)

// The limits readers keep, and writers check.
const (
	// MostPhoneBrowsers is how many browser keys one phone has: past
	// them readers take the first ones only.
	MostPhoneBrowsers = 16
	// MostPhoneDevices is how many computers one phone's list names.
	MostPhoneDevices = 128
	// MostBrowserName is the longest browser name, in bytes.
	MostBrowserName = 64
	// MostKakelHubs is how many hubs were ever given an address: one
	// for each address of KakelRange.
	MostKakelHubs = 254
)

// PhoneKakel says that a phone may open kakel in its browser, and what
// it may use there. A phone without it does what it did before.
type PhoneKakel struct {
	// All says the phone may use every computer of the network, also
	// ones added later. Devices is then not read.
	All bool `json:"all,omitzero"`
	// Devices are the computers it may use, by device ID, when All is
	// false. None is none.
	Devices []string `json:"devices,omitempty"`
	// Keys are its browsers' keys, each for one hub.
	Keys []PhoneBrowser `json:"keys,omitempty"`
	// PIN is the PIN's hash. Nil, with NoPIN false, is a PIN asked for
	// and not chosen yet: no computer lets the phone in then.
	PIN *PhonePIN `json:"pin,omitzero"`
	// NoPIN says no PIN is asked for.
	NoPIN bool `json:"noPin,omitzero"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`

	// raw is the entry as it came, when it isn't one this kakel can
	// read: it is passed on as it is, and readers skip it.
	raw jsontext.Value
}

// PhoneBrowser is the key of one browser on the phone, for one hub.
type PhoneBrowser struct {
	// Hub is the address of the hub it was paired through, in
	// KakelRange (KakelHub.Addr). It works through that hub alone.
	Hub netip.Addr `json:"hub"`
	// Key is the browser's Ed25519 public key.
	Key ed25519.PublicKey `json:"key"`
	// Browser is what the browser calls itself, as Firefox on Android.
	Browser string `json:"browser"`
	// At is when it paired, in Unix milliseconds.
	At int64 `json:"at"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`

	raw jsontext.Value
}

// PhonePIN is the hash of a phone's PIN: Argon2id, with the cost it was
// made with, so that a later kakel may make it costlier.
type PhonePIN struct {
	Hash []byte `json:"hash"`
	Salt []byte `json:"salt"`
	// Time is Argon2id's passes, and Memory its memory in KiB. One thread.
	Time   int `json:"time"`
	Memory int `json:"memory"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`
}

// KakelHub is a hub's address for the page. Once given, an address is that
// hub's for ever: unticked, the entry stays with Off set, and ticked again
// the hub has the same address. An entry is never taken off, also after its
// hub is removed, so no other hub is given the address.
type KakelHub struct {
	// Hub is the relay's Address in the roster (Relay.Address), which
	// stays as long as the hub is in it.
	Hub string `json:"hub"`
	// Addr is its address in KakelRange.
	Addr netip.Addr `json:"addr"`
	// Off says the hub is unticked: it doesn't show kakel, and no
	// computer lets a phone in through it. Set too when the hub is no
	// longer in the roster.
	Off bool `json:"off,omitzero"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`

	raw jsontext.Value
}

// The UnmarshalJSON methods keep an entry of the wrong shape as it came,
// for readers to skip: a field of the wrong JSON type fails one entry,
// never the roster.

// UnmarshalJSON reads a phone's kakel entry, or keeps one it can't.
func (k *PhoneKakel) UnmarshalJSON(b []byte) error {
	type plain PhoneKakel
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		*k = PhoneKakel{raw: slices.Clone(b)}
		return nil
	}
	*k = PhoneKakel(p)
	return nil
}

// MarshalJSON writes it, or the entry as it came.
func (k PhoneKakel) MarshalJSON() ([]byte, error) {
	if k.raw != nil {
		return slices.Clone(k.raw), nil
	}
	type plain PhoneKakel
	return json.Marshal(plain(k))
}

// UnmarshalJSON reads a browser's key, or keeps one it can't.
func (b *PhoneBrowser) UnmarshalJSON(data []byte) error {
	type plain PhoneBrowser
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		*b = PhoneBrowser{raw: slices.Clone(data)}
		return nil
	}
	*b = PhoneBrowser(p)
	return nil
}

// MarshalJSON writes it, or the key as it came.
func (b PhoneBrowser) MarshalJSON() ([]byte, error) {
	if b.raw != nil {
		return slices.Clone(b.raw), nil
	}
	type plain PhoneBrowser
	return json.Marshal(plain(b))
}

// UnmarshalJSON reads a hub's address entry, or keeps one it can't.
func (h *KakelHub) UnmarshalJSON(b []byte) error {
	type plain KakelHub
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		*h = KakelHub{raw: slices.Clone(b)}
		return nil
	}
	*h = KakelHub(p)
	return nil
}

// MarshalJSON writes it, or the entry as it came.
func (h KakelHub) MarshalJSON() ([]byte, error) {
	if h.raw != nil {
		return slices.Clone(h.raw), nil
	}
	type plain KakelHub
	return json.Marshal(plain(h))
}

// Read reports whether this kakel could read the entry.
func (k *PhoneKakel) Read() bool { return k != nil && k.raw == nil }

// Read reports whether this kakel could read the key.
func (b PhoneBrowser) Read() bool { return b.raw == nil }

// Read reports whether this kakel could read the entry.
func (h KakelHub) Read() bool { return h.raw == nil }

func (k *PhoneKakel) clone() *PhoneKakel {
	if k == nil {
		return nil
	}
	c := *k
	c.Devices = slices.Clone(k.Devices)
	c.Keys = nil
	for _, b := range k.Keys {
		c.Keys = append(c.Keys, b.clone())
	}
	if k.PIN != nil {
		p := *k.PIN
		p.Hash, p.Salt, p.Unknown = slices.Clone(k.PIN.Hash), slices.Clone(k.PIN.Salt), slices.Clone(k.PIN.Unknown)
		c.PIN = &p
	}
	c.Unknown = slices.Clone(k.Unknown)
	c.raw = slices.Clone(k.raw)
	return &c
}

// Clone is a copy of k that shares nothing with it.
func (k *PhoneKakel) Clone() *PhoneKakel { return k.clone() }

func (b PhoneBrowser) clone() PhoneBrowser {
	b.Key = slices.Clone(b.Key)
	b.Unknown = slices.Clone(b.Unknown)
	b.raw = slices.Clone(b.raw)
	return b
}

func (h KakelHub) clone() KakelHub {
	h.Unknown = slices.Clone(h.Unknown)
	h.raw = slices.Clone(h.raw)
	return h
}

// KakelAddrOK reports whether a is an address a hub may have for the page:
// plain IPv4 in 10.98.100.1 to .254.
func KakelAddrOK(a netip.Addr) bool {
	return a.Is4() && kakelNet.Contains(a) && a.As4()[3] != 0 && a.As4()[3] != 255
}

// BrowserNameOK reports whether name is one a browser's key may carry: 1 to
// MostBrowserName bytes of UTF-8, with no control characters.
func BrowserNameOK(name string) bool {
	return name != "" && len(name) <= MostBrowserName && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

// The cost of a PIN's hash readers take: past it a roster could make each
// try cost a small server too much.
const (
	mostPINTime   = 4
	mostPINMemory = 64 << 10
)

// pinOK reports whether p is a hash readers take.
func (p *PhonePIN) pinOK() bool {
	return p != nil && len(p.Hash) == 32 && len(p.Salt) >= 16 && len(p.Salt) <= 64 &&
		p.Time >= 1 && p.Time <= mostPINTime && p.Memory >= 8 && p.Memory <= mostPINMemory
}

// What a new PIN's hash costs: some 30 ms and 19 MiB, which a small
// server affords at every try. Six digits are found by trying them all,
// whatever it costs; the hash only makes that slower.
const (
	pinTime   = 2
	pinMemory = 19 << 10
)

// pinKey is the hash of pin, for the phone phone, made as p says.
func (p *PhonePIN) pinKey(phone, pin string) []byte {
	in := []byte("kakel-phone-pin-v1\x00" + phone + "\x00" + pin)
	return argon2.IDKey(in, p.Salt, uint32(p.Time), uint32(p.Memory), 1, 32)
}

// HashPIN makes the hash of pin, the phone phone's PIN, with a new salt.
func HashPIN(phone, pin string) PhonePIN {
	p := PhonePIN{Salt: make([]byte, 16), Time: pinTime, Memory: pinMemory}
	if unhurried.Off {
		p.Time, p.Memory = 1, 8
	}
	_, _ = rand.Read(p.Salt)
	p.Hash = p.pinKey(phone, pin)
	return p
}

// Matches reports whether pin is the PIN p is the hash of, for the phone
// phone. A hash readers don't take matches nothing.
func (p *PhonePIN) Matches(phone, pin string) bool {
	if !p.pinOK() {
		return false
	}
	return subtle.ConstantTimeCompare(p.pinKey(phone, pin), p.Hash) == 1
}

// LiveKakelHubs are the hubs that show kakel on the phones, as readers take
// them: of the first MostKakelHubs entries, each this kakel can read, with
// an address KakelAddrOK takes, not Off, and naming a relay of the roster.
// An address or a hub two entries have is taken off both: neither is let in
// through.
func (r *Roster) LiveKakelHubs() []KakelHub {
	all := r.KakelHubs[:min(len(r.KakelHubs), MostKakelHubs)]
	addrs, hubs := map[netip.Addr]int{}, map[string]int{}
	for _, h := range all {
		if h.Read() {
			addrs[sameAddr(h.Addr)]++
			hubs[h.Hub]++
		}
	}
	var out []KakelHub
	for _, h := range all {
		if !h.Read() || h.Off || !KakelAddrOK(h.Addr) || addrs[sameAddr(h.Addr)] > 1 || hubs[h.Hub] > 1 {
			continue
		}
		if !slices.ContainsFunc(r.Relays, func(rl Relay) bool { return rl.Address == h.Hub }) {
			continue
		}
		out = append(out, h.clone())
	}
	return out
}

// KakelHubOf is the address the relay at address shows kakel at, and false
// when it shows none (LiveKakelHubs).
func (r *Roster) KakelHubOf(address string) (netip.Addr, bool) {
	for _, h := range r.LiveKakelHubs() {
		if h.Hub == address {
			return h.Addr, true
		}
	}
	return netip.Addr{}, false
}

// KakelHubEntry is the entry for the relay at address, ticked or not, and
// false for none this kakel can read.
func (r *Roster) KakelHubEntry(address string) (KakelHub, bool) {
	for _, h := range r.KakelHubs {
		if h.Read() && h.Hub == address {
			return h.clone(), true
		}
	}
	return KakelHub{}, false
}

// CarryKakelHub moves the hub's address for the page from the relay at from
// to the relay at to, in r, a roster being edited: for a hub put in its own
// place with a new certificate, and so a new Address. Its tick and address
// stay with it, and so do its phones' browser keys, which name the address.
// It reports whether it moved one: not when from has no entry this kakel
// can read, or to has one of its own already.
func (r *Roster) CarryKakelHub(from, to string) bool {
	if from == to || slices.ContainsFunc(r.KakelHubs, func(h KakelHub) bool { return h.Read() && h.Hub == to }) {
		return false
	}
	i := slices.IndexFunc(r.KakelHubs, func(h KakelHub) bool { return h.Read() && h.Hub == from })
	if i < 0 {
		return false
	}
	// A copy: the roster being edited may share its list with another.
	r.KakelHubs = slices.Clone(r.KakelHubs)
	r.KakelHubs[i] = r.KakelHubs[i].clone()
	r.KakelHubs[i].Hub = to
	return true
}

// NextKakelAddr is the address a hub that never had one is given: the one
// after the highest any entry ever had, so none is given twice. False when
// none is left.
func (r *Roster) NextKakelAddr() (netip.Addr, bool) {
	top := byte(0)
	for _, h := range r.KakelHubs {
		if h.Read() && h.Addr.Is4() && kakelNet.Contains(h.Addr) {
			top = max(top, h.Addr.As4()[3])
		}
	}
	if top >= 254 || len(r.KakelHubs) >= MostKakelHubs {
		return netip.Addr{}, false
	}
	return netip.AddrFrom4([4]byte{10, 98, 100, top + 1}), true
}

// PhoneKakelOf is the phone id's kakel entry as readers take it, and false
// when the phone isn't live (LivePhones), has none, or has one this kakel
// can't read. What it holds is a copy, with only what readers take:
//
//   - Devices keeps the IDs of devices in the roster, of the first
//     MostPhoneDevices, each once.
//   - Keys keeps, of the first MostPhoneBrowsers, each key this kakel can
//     read with 32 bytes, a name BrowserNameOK takes, a time, and a hub of
//     LiveKakelHubs. A key two entries have is taken off both.
//   - A PIN readers don't take, or one beside NoPIN, leaves no PIN and
//     NoPIN false: a PIN asked for and not chosen, so nobody is let in.
func (r *Roster) PhoneKakelOf(id string) (PhoneKakel, bool) {
	live := r.LivePhones()
	i := slices.IndexFunc(live, func(p Phone) bool { return p.ID == id })
	if i < 0 {
		return PhoneKakel{}, false
	}
	k := live[i].Kakel
	if !k.Read() {
		return PhoneKakel{}, false
	}
	out := PhoneKakel{All: k.All, NoPIN: k.NoPIN, Unknown: slices.Clone(k.Unknown)}
	if !k.All {
		for _, d := range k.Devices[:min(len(k.Devices), MostPhoneDevices)] {
			if _, in := r.Device(d); in && !slices.Contains(out.Devices, d) {
				out.Devices = append(out.Devices, d)
			}
		}
	}
	hubs := map[netip.Addr]bool{}
	for _, h := range r.LiveKakelHubs() {
		hubs[sameAddr(h.Addr)] = true
	}
	keys := k.Keys[:min(len(k.Keys), MostPhoneBrowsers)]
	seen := map[string]int{}
	for _, b := range keys {
		if b.Read() {
			seen[string(b.Key)]++
		}
	}
	for _, b := range keys {
		if b.Read() && len(b.Key) == ed25519.PublicKeySize && seen[string(b.Key)] == 1 && BrowserNameOK(b.Browser) &&
			b.At > 0 && b.Hub.Is4() && hubs[b.Hub] {
			out.Keys = append(out.Keys, b.clone())
		}
	}
	switch {
	case k.PIN != nil && k.NoPIN:
		out.NoPIN = false
	case k.PIN.pinOK():
		out.PIN = k.clone().PIN
	}
	return out, true
}

// Uses reports whether the phone's entry k, as PhoneKakelOf returns it, lets
// it use the computer device.
func (k PhoneKakel) Uses(device string) bool { return k.All || slices.Contains(k.Devices, device) }

// KeysFor are the keys of k, as PhoneKakelOf returns it, that work through
// the hub at addr.
func (k PhoneKakel) KeysFor(addr netip.Addr) []PhoneBrowser {
	var out []PhoneBrowser
	for _, b := range k.Keys {
		if b.Hub == sameAddr(addr) {
			out = append(out, b.clone())
		}
	}
	return out
}

// tidyKakel takes off what no longer has a place, as a version is signed: a
// computer that left from the phones' lists, the keys for a hub no longer in
// the roster, and the tick of such a hub, whose entry stays, so its address
// is never given again. What this kakel can't read stays as it came.
func (r *Roster) tidyKakel() {
	// Copies: the roster being signed may share its lists with another.
	relays := map[string]bool{}
	for _, rl := range r.Relays {
		relays[rl.Address] = true
	}
	hubs := map[netip.Addr]bool{}
	r.KakelHubs = slices.Clone(r.KakelHubs)
	for i, h := range r.KakelHubs {
		if !h.Read() {
			continue
		}
		if !relays[h.Hub] {
			r.KakelHubs[i].Off = true
			continue
		}
		hubs[sameAddr(h.Addr)] = true
	}
	r.Phones = slices.Clone(r.Phones)
	for i := range r.Phones {
		if !r.Phones[i].Kakel.Read() {
			continue
		}
		k := r.Phones[i].Kakel.clone()
		k.Devices = slices.DeleteFunc(k.Devices, func(d string) bool {
			_, in := r.Device(d)
			return !in
		})
		if len(k.Devices) == 0 {
			k.Devices = nil
		}
		k.Keys = slices.DeleteFunc(k.Keys, func(b PhoneBrowser) bool { return b.Read() && !hubs[sameAddr(b.Hub)] })
		if len(k.Keys) == 0 {
			k.Keys = nil
		}
		r.Phones[i].Kakel = k
	}
}

// cloneKakelHubs deep-copies the hubs' addresses of r into n, for Next.
func (r *Roster) cloneKakelHubs(n *Roster) {
	for _, h := range r.KakelHubs {
		n.KakelHubs = append(n.KakelHubs, h.clone())
	}
}

// Record kinds for kakel on the phone.
const (
	// KindPhoneLock is a phone locked by one computer after too many
	// wrong PINs, in a record of that computer's own, which every
	// computer of the network reads (PhoneLockBody).
	KindPhoneLock = "phone-lock" // own
	// KindPhoneUnlock is the network's one record, for each phone, of
	// the locks a laptop or desktop cleared (PhoneUnlockBody).
	KindPhoneUnlock = "phone-unlock" // shared
)

// PhoneLockBody is the body of a KindPhoneLock record.
type PhoneLockBody struct {
	// Phone is the phone's ID.
	Phone string `json:"phone"`
	// Lock tells this lock apart from the ones before it, so that
	// Unlock clears it and no lock to come.
	Lock string `json:"lock"`
	// Salt is the salt of the PIN that was tried: a new PIN, as a new
	// pairing chooses, ends the lock.
	Salt []byte `json:"salt"`
	// At is when it was locked, in Unix milliseconds.
	At int64 `json:"at"`
}

// PhoneUnlockBody is the body of a KindPhoneUnlock record.
type PhoneUnlockBody struct {
	// Phone is the phone's ID.
	Phone string `json:"phone"`
	// Locks are the locks cleared, by their Lock.
	Locks []string `json:"locks"`
}

// MostPhoneUnlocks is how many cleared locks a phone's unlock record names.
const MostPhoneUnlocks = 256

// PhoneLockID is the ID of the lock record that the computer device keeps
// for the phone phone: one for each, starting with the computer's own
// prefix, as an own record's does.
func PhoneLockID(device, phone string) string {
	sum := sha256.Sum256([]byte("kakel phone lock\x00" + device + "\x00" + phone))
	id := IDPrefix(device)
	return id + hex.EncodeToString(sum[:])[:2*idLen-len(id)]
}

// PhoneUnlockID is the ID of the phone phone's unlock record in the network
// networkID: one every kakel picks alike.
func PhoneUnlockID(networkID, phone string) string {
	sum := sha256.Sum256([]byte("kakel phone unlock\x00" + networkID + "\x00" + phone))
	return hex.EncodeToString(sum[:idLen])
}

// NewLockID makes the Lock of a new lock.
func NewLockID() string { return NewID() }

// Locks reports whether the lock l still locks the phone of entry k, as
// PhoneKakelOf returns it: its PIN is the one tried, and no unlock in
// cleared names it.
func (l PhoneLockBody) Locks(k PhoneKakel, cleared []string) bool {
	return k.PIN != nil && len(l.Salt) > 0 && bytes.Equal(l.Salt, k.PIN.Salt) && l.Lock != "" && !slices.Contains(cleared, l.Lock)
}
