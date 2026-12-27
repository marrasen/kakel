package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Phones on your network (review/phones-plan.md). Only an admin kakel
// signs the roster, so only an admin kakel adds, changes or removes a
// phone, an address or a relay's WireGuard key. Each change is one
// roster version, signed again on top of another admin's when that one
// was first, as Approve and Remove do. A phone never holds the data key,
// so none of these starts a new epoch.
//
// The phone's private WireGuard key never comes here: the caller makes
// it (NewWireGuardKey), keeps it in the vault under the phone's ID, and
// hands over the public half.

// errPhonesAdmin says only an admin kakel changes phones.
var errPhonesAdmin = errors.New("only a laptop or desktop in the network adds or changes phones")

// PhoneBody is the body of a phone record (network.KindPhone), whose ID
// is the phone's: its name, and the kakel whose vault keeps its key.
type PhoneBody struct {
	Phone  string `json:"phone"`
	Name   string `json:"name"`
	KeptBy string `json:"keptBy"`
	// Key is the public half of the key KeptBy was said to keep, as
	// base64: once the phone has another, KeptBy says nothing of it. ""
	// in a record from before this was kept.
	Key string `json:"key,omitempty"`
	// Names says names for phones were on as the phone's codes were made:
	// it asks the relay for every name. One whose codes were made with
	// them off asks it for none.
	Names bool `json:"names,omitempty"`
	// Kakel are the hubs' addresses for kakel on the phone that the
	// phone's codes send into their tunnels, as they were shown last: a hub
	// ticked since is missing, and the phone needs its code again. None in
	// a record from before this was kept, or from an older kakel.
	Kakel []netip.Addr `json:"kakel,omitempty"`
}

// PhoneSettingsBody is the body of the network's one phone settings
// record (network.KindPhoneSettings), which no relay can read.
type PhoneSettingsBody struct {
	// Via are the relays, by WireGuard key, that carry a new address
	// unless the user ticks others: nil while none were ever chosen.
	Via [][]byte `json:"via"`
	// Relays are more of those, by address: each had no WireGuard key in
	// the network as it was chosen. Its key takes its place as it comes
	// (SetRelayWireGuard).
	Relays []string `json:"relays,omitempty"`
	// Names are what phones call the addresses, kept here while names are
	// off, so that they come back.
	Names []KeptPhoneName `json:"names,omitempty"`
}

// KeptPhoneName is the name of an address of the map while names are off.
type KeptPhoneName struct {
	Addr   netip.AddrPort `json:"addr"`
	Device string         `json:"device"`
	Port   string         `json:"port"`
	Name   string         `json:"name"`
}

// NameOf is the name kept for the address a, "" for none.
func (b PhoneSettingsBody) NameOf(a network.PhoneAddr) string {
	for _, k := range b.Names {
		if k.Addr == a.Addr && k.Device == a.Device && k.Port == a.Port {
			return k.Name
		}
	}
	return ""
}

// keepNames keeps the names of addrs, each its own or the one kept for it
// already, and forgets those of addresses no longer there.
func (b *PhoneSettingsBody) keepNames(addrs []network.PhoneAddr) {
	var out []KeptPhoneName
	for _, a := range addrs {
		name := a.Name
		if name == "" {
			name = b.NameOf(a)
		}
		if name != "" {
			out = append(out, KeptPhoneName{Addr: a.Addr, Device: a.Device, Port: a.Port, Name: name})
		}
	}
	b.Names = out
}

// PhoneSettingsID is the ID of a network's phone settings record: one
// ID every kakel of the network picks alike.
func PhoneSettingsID(networkID string) string {
	sum := sha256.Sum256([]byte("kakel phone settings\x00" + networkID))
	return hex.EncodeToString(sum[:16])
}

// NewWireGuardKey makes a phone's WireGuard key pair.
func NewWireGuardKey() (*ecdh.PrivateKey, error) { return ecdh.X25519().GenerateKey(rand.Reader) }

// CheckPhoneName says what is wrong with a phone's name, nil when
// nothing is.
func CheckPhoneName(name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("give the phone a name, as pixel")
	case len(name) > 64:
		return errors.New("a phone's name is 64 bytes at most: give it a shorter one")
	case !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		return errors.New("a phone's name can't hold control characters")
	}
	return nil
}

// checkWGKey says what is wrong with a WireGuard public key.
func checkWGKey(key []byte) error {
	if len(key) != 32 {
		return fmt.Errorf("a WireGuard key is 32 bytes, not %d", len(key))
	}
	return nil
}

// wgKeyUsed is who has key in r already, "" for no one: a phone's ID
// or a relay's address.
func wgKeyUsed(r *network.Roster, key []byte) string {
	for _, p := range r.Phones {
		if bytes.Equal(p.WireGuard, key) {
			return "the phone " + network.IDPrefix(p.ID)
		}
	}
	for _, rl := range r.Relays {
		if rl.WireGuard != nil && bytes.Equal(rl.WireGuard.Key, key) {
			return "the hub at " + rl.Where()
		}
	}
	return ""
}

// phonesAdmin refuses a kakel that may not change phones.
func (m *Member) phonesAdmin() error {
	if !m.Joined() || m.Info.Role != network.RoleAdmin {
		return errPhonesAdmin
	}
	return nil
}

// Phones are the phone records the local copy holds, by phone ID.
func (m *Member) Phones() map[string]PhoneBody {
	out := map[string]PhoneBody{}
	recs, _, err := m.Opened(network.KindPhone)
	if err != nil {
		return out
	}
	for _, rec := range recs {
		var b PhoneBody
		if json.Unmarshal(rec.Body, &b) == nil && b.Phone == rec.ID {
			out[rec.ID] = b
		}
	}
	return out
}

// PhonesKeptBy are the IDs of the phones in the roster whose key the
// kakel device keeps, as their records say: the phones that lose their
// codes when it is removed.
func (m *Member) PhonesKeptBy(device string) []string {
	r, err := m.Roster()
	if err != nil {
		return nil
	}
	bodies := m.Phones()
	var out []string
	for _, p := range r.Phones {
		if b, ok := bodies[p.ID]; ok && b.KeptBy == device {
			out = append(out, p.ID)
		}
	}
	return out
}

// KeyIs reports whether the record was written for the phone's public key key.
func (b PhoneBody) KeyIs(key []byte) bool { return b.Key == phoneKeyText(key) }

func phoneKeyText(key []byte) string { return base64.StdEncoding.EncodeToString(key) }

// writePhone writes the phone record for id, named name, whose key, with
// the public half key, is kept here, and whose codes were made with names
// on or off.
func (m *Member) writePhone(id, name string, key []byte, names bool, kakel []netip.Addr) error {
	body, err := json.Marshal(PhoneBody{Phone: id, Name: name, KeptBy: m.Info.Device, Key: phoneKeyText(key), Names: names, Kakel: kakel})
	if err != nil {
		return err
	}
	return m.WriteShared(id, network.KindPhone, body)
}

// RenamePhone calls the phone id name, in its record. Who keeps its key
// stays as it is. No roster version is signed: no relay knows the name.
func (m *Member) RenamePhone(id, name string) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	if err := m.phoneNameFree(name, id); err != nil {
		return err
	}
	return m.changePhoneRecord(id, func(b *PhoneBody) { b.Name = name })
}

// PhoneCodesMade notes whether names were on as the phone's codes were
// shown last, and the hubs' addresses for kakel they hold.
func (m *Member) PhoneCodesMade(id string, names bool, kakel []netip.Addr) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	return m.changePhoneRecord(id, func(b *PhoneBody) { b.Names, b.Kakel = names, slices.Clone(kakel) })
}

// KeepPhone says in the record of the phone id that this kakel keeps its
// key, whose public half is key: an error when the phone has another by
// now. A kakel still in the network that the record names stays, unless
// made says this kakel made the key and the record is about another: then
// that one's can't be the phone's. One whose record is about this key
// stays even so: two kakels with copies of a key would else take the phone
// from each other for ever. name is what the phone is called when no
// record says. It reports whether the record changed.
func (m *Member) KeepPhone(id string, key []byte, name string, made bool) (bool, error) {
	if err := m.phonesAdmin(); err != nil {
		return false, err
	}
	r, err := m.Roster()
	if err != nil {
		return false, err
	}
	if p, in := r.Phone(id); !in || !bytes.Equal(p.WireGuard, key) {
		return false, fmt.Errorf("phone %s doesn't have that key any more", network.IDPrefix(id))
	}
	b, known := m.Phones()[id]
	if _, in := r.Device(b.KeptBy); in && b.KeptBy != m.Info.Device && (!made || b.KeyIs(key)) {
		return false, nil
	}
	if known && b.KeptBy == m.Info.Device && b.KeyIs(key) {
		return false, nil
	}
	if known {
		return true, m.changePhoneRecord(id, func(b *PhoneBody) { b.KeptBy, b.Key = m.Info.Device, phoneKeyText(key) })
	}
	if CheckPhoneName(name) != nil {
		name = "phone " + network.IDPrefix(id)
	}
	return true, m.writePhone(id, name, key, false, nil)
}

// changePhoneRecord changes the record of the phone id, which must be in
// the network, by edit. One that stays the same is not written.
func (m *Member) changePhoneRecord(id string, edit func(b *PhoneBody)) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	if _, in := r.Phone(id); !in {
		return errors.New("the phone is not in the network any more")
	}
	b, ok := m.Phones()[id]
	if !ok {
		return errors.New("the phone's name hasn't reached this kakel yet: try again once it has")
	}
	was := b
	was.Kakel = slices.Clone(b.Kakel)
	if edit(&b); sameJSON(b, was) {
		return nil
	}
	body, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return m.WriteShared(id, network.KindPhone, body)
}

// kakelAddrs are the addresses of the hubs that show kakel now, as the codes
// made from the roster held send into their tunnels.
func (m *Member) kakelAddrs() []netip.Addr {
	var out []netip.Addr
	for _, h := range m.KakelHubs() {
		out = append(out, h.Addr)
	}
	return out
}

// freePhoneAddr is the first address from 10.98.98.2 up that no phone in
// r has, in any form.
func freePhoneAddr(r *network.Roster) (netip.Addr, bool) {
	used := map[netip.Addr]bool{}
	for _, p := range r.Phones {
		used[p.Addr.Unmap().WithZone("")] = true
	}
	for i := 2; i < 255; i++ {
		a := netip.AddrFrom4([4]byte{10, 98, 98, byte(i)})
		if !used[a] {
			return a, true
		}
	}
	return netip.Addr{}, false
}

// NewPhoneName says what is wrong with name for a phone to add, nil when
// nothing is: no name, or one another phone of the network has.
func (m *Member) NewPhoneName(name string) error { return m.phoneNameFree(name, "") }

// phoneNameFree is NewPhoneName for the phone id, which may keep its own
// name, or for a new one with "".
func (m *Member) phoneNameFree(name, id string) error {
	if err := CheckPhoneName(name); err != nil {
		return err
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	bodies := m.Phones()
	for _, p := range r.Phones {
		if b, ok := bodies[p.ID]; ok && p.ID != id && strings.EqualFold(strings.TrimSpace(b.Name), strings.TrimSpace(name)) {
			return fmt.Errorf("a phone called %s is in the network already: give this one another name", b.Name)
		}
	}
	return nil
}

// AddPhone adds a phone called name, with the ID id, from network.NewID,
// and the WireGuard public key key, signed with admin, this kakel's
// admin key. The caller makes the ID, so it can keep the private key
// under it before anything is signed. It takes the first free address in
// 10.98.98.0/24, and writes the phone's record, kept here, for the next
// sync. It returns the phone as the roster has it.
func (m *Member) AddPhone(ctx context.Context, admin ed25519.PrivateKey, id, name string, key []byte) (network.Phone, error) {
	return m.AddPhoneWith(ctx, admin, id, name, key, PhoneWith{})
}

// PhoneWith is what Add a phone sets for kakel on the phone as it adds one:
// all in the version that adds it, so that nothing is left half made.
type PhoneWith struct {
	// Kakel is the phone's entry, nil for a phone that doesn't open kakel
	// in its browser. Only All, Devices and NoPIN are read.
	Kakel *network.PhoneKakel
	// Hubs are the relays, by Address, ticked to show kakel on the phones
	// in the same version, as the first phone that opens kakel is added.
	Hubs []string
}

// AddPhoneWith is AddPhone, with what with says for kakel on the phone.
func (m *Member) AddPhoneWith(ctx context.Context, admin ed25519.PrivateKey, id, name string, key []byte, with PhoneWith) (network.Phone, error) {
	if err := m.phonesAdmin(); err != nil {
		return network.Phone{}, err
	}
	if err := m.NewPhoneName(name); err != nil {
		return network.Phone{}, err
	}
	if err := checkWGKey(key); err != nil {
		return network.Phone{}, err
	}
	if !network.ValidID(id) {
		return network.Phone{}, errors.New("a phone's ID is made with network.NewID")
	}
	var kakel *network.PhoneKakel
	if k := with.Kakel; k != nil {
		if len(k.Devices) > network.MostPhoneDevices {
			return network.Phone{}, fmt.Errorf("a phone may use %d computers at most, not %d: choose all of them instead", network.MostPhoneDevices, len(k.Devices))
		}
		kakel = &network.PhoneKakel{All: k.All, NoPIN: k.NoPIN}
		if !k.All {
			for _, d := range k.Devices {
				if !slices.Contains(kakel.Devices, d) {
					kakel.Devices = append(kakel.Devices, d)
				}
			}
		}
	}
	var added network.Phone
	var names bool
	var hubs []netip.Addr
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		names, hubs = next.PhoneNames, nil
		// Our own change, pushed on an earlier pass whose answer was
		// lost, is already there.
		if i := slices.IndexFunc(next.Phones, func(p network.Phone) bool { return p.ID == id }); i >= 0 {
			if !bytes.Equal(next.Phones[i].WireGuard, key) {
				return false, errors.New("another phone has that ID: try again")
			}
			added = next.Phones[i]
			return false, nil
		}
		if len(next.Phones) >= network.MostPhones {
			return false, fmt.Errorf("the network has %d phones, the most it takes: remove one to add %s", network.MostPhones, name)
		}
		if who := wgKeyUsed(next, key); who != "" {
			return false, fmt.Errorf("that WireGuard key is %s's already", who)
		}
		addr, ok := freePhoneAddr(next)
		if !ok {
			return false, fmt.Errorf("no address in %s is free for %s", network.PhonesRange, name)
		}
		if slices.ContainsFunc(next.Devices, func(d network.Device) bool { return network.IDPrefix(d.ID) == network.IDPrefix(id) }) {
			return false, errors.New("a kakel has an ID like the phone's: try again")
		}
		added = network.Phone{ID: id, WireGuard: slices.Clone(key), Addr: addr, Kakel: kakel.Clone()}
		var devices []string
		if kakel != nil {
			devices = kakel.Devices
		}
		for _, d := range devices {
			if _, in := next.Device(d); !in {
				return false, fmt.Errorf("computer %s is not in the network any more", network.IDPrefix(d))
			}
		}
		for _, h := range with.Hubs {
			if _, _, err := tickHub(next, h, true); err != nil {
				return false, err
			}
		}
		next.Phones = append(next.Phones, added)
		for _, h := range next.LiveKakelHubs() {
			hubs = append(hubs, h.Addr)
		}
		return true, nil
	})
	if err != nil {
		return network.Phone{}, err
	}
	if err := m.writePhone(added.ID, name, key, names, hubs); err != nil {
		return added, fmt.Errorf("%s is in the network, but its name wasn't kept: %w", name, err)
	}
	return added, nil
}

// EveryRelayHolds gives every relay in the roster the newest version
// held, and returns an error naming each that doesn't hold it after, and
// why. A phone's code is shown only once it returns nil: each relay then
// knows the phone, and that the map it carries is the newest.
func (m *Member) EveryRelayHolds(ctx context.Context) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	names := r.RelayNames()
	errs := make([]error, len(r.Relays))
	for i, rl := range r.Relays {
		c := m.clientAs(rl, m.keys().Device)
		err := Part(ctx, answerWithin, rl.Address, func(each context.Context) error {
			p, err := c.Rosters(each, r.Version-1)
			if err == nil && !holdsVersion(p, r) {
				if _, _, err = m.Sync(each, c, 0); err == nil {
					p, err = c.Rosters(each, r.Version-1)
				}
			}
			if err == nil && !holdsVersion(p, r) {
				err = errors.New("it holds another version of the network")
			}
			return err
		})
		c.Close()
		if err != nil {
			errs[i] = fmt.Errorf("%s, the hub at %s, didn't take the change: %w", names[i], rl.Where(), err)
		}
	}
	return errors.Join(errs...)
}

// holdsVersion reports whether p, pulled after the version before r's,
// ends in r or in a version after it.
func holdsVersion(p relay.RosterPull, r *network.Roster) bool {
	for _, sr := range p.Rosters {
		if h := sha256.Sum256(sr.Data); bytes.Equal(h[:], r.Hash()) {
			return true
		}
	}
	return false
}

// RemovePhone takes the phone id off the roster, signed with admin, and
// deletes its record. Each relay drops the peer as it takes the version.
// The data key stays: a phone never held it. A phone the roster doesn't
// list is no error.
func (m *Member) RemovePhone(ctx context.Context, admin ed25519.PrivateKey, id string) error {
	return m.removePhone(ctx, admin, id, func(network.Phone) bool { return true })
}

// removePhone is RemovePhone for a phone that is still the one meant, as
// the newest roster has it; any other is left, with ErrPhoneTaken.
func (m *Member) removePhone(ctx context.Context, admin ed25519.PrivateKey, id string, meant func(network.Phone) bool) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	if _, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		if p, in := next.Phone(id); in && !meant(p) {
			return false, ErrPhoneTaken
		}
		was := len(next.Phones)
		next.Phones = slices.DeleteFunc(next.Phones, func(p network.Phone) bool { return p.ID == id })
		return len(next.Phones) != was, nil
	}); err != nil {
		return err
	}
	if _, ok, err := m.Store.Record(id); err != nil || !ok {
		return err
	}
	if err := m.DeleteShared(id, network.KindPhone); err != nil {
		return fmt.Errorf("the phone is off the network, but its name stays until the next try: %w", err)
	}
	return nil
}

// NewPhoneKey gives the phone id the WireGuard public key key, signed
// with admin, and moves its record to say this kakel keeps the key. The
// old key stops on each relay as it takes the version. This is also how
// a phone whose keeping kakel is lost gets its codes back.
func (m *Member) NewPhoneKey(ctx context.Context, admin ed25519.PrivateKey, id string, key []byte) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	if err := checkWGKey(key); err != nil {
		return err
	}
	name := m.Phones()[id].Name
	if name == "" {
		name = "phone " + network.IDPrefix(id)
	}
	var names bool
	if _, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		names = next.PhoneNames
		i := slices.IndexFunc(next.Phones, func(p network.Phone) bool { return p.ID == id })
		if i < 0 {
			return false, fmt.Errorf("%s is not in the network any more", name)
		}
		if bytes.Equal(next.Phones[i].WireGuard, key) {
			return false, nil
		}
		if who := wgKeyUsed(next, key); who != "" {
			return false, fmt.Errorf("that WireGuard key is %s's already", who)
		}
		next.Phones[i].WireGuard = slices.Clone(key)
		return true, nil
	}); err != nil {
		return err
	}
	if err := m.writePhone(id, name, key, names, m.kakelAddrs()); err != nil {
		return fmt.Errorf("%s has its new key, but its record doesn't say this kakel keeps it yet: %w", name, err)
	}
	return nil
}

// SetPhoneNames turns the name server in the tunnel on or off, signed
// with admin. Turned off, the names leave the roster, which every relay
// reads, and are kept in the phone settings record, which none can. Turned
// on, each address gets its name back in the same version, or a new one
// (PhoneNameFor).
func (m *Member) SetPhoneNames(ctx context.Context, admin ed25519.PrivateKey, on bool) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	kakels := m.Names()
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		if next.PhoneNames == on {
			return false, nil
		}
		next.PhoneNames = on
		set, _ := m.PhoneSettings()
		if !on {
			// Kept before they go: one lost could not be given back.
			set.keepNames(next.PhoneAddrs)
			if err := m.SetPhoneSettings(set); err != nil {
				return false, fmt.Errorf("the names couldn't be kept for later, so they stay on: %w", err)
			}
			for i := range next.PhoneAddrs {
				next.PhoneAddrs[i].Name = ""
			}
			return true, nil
		}
		for i, a := range next.PhoneAddrs {
			name := set.NameOf(a)
			if a.Name == "" && name != "" && name != phoneStartName && network.PhoneNameOK(name) &&
				!slices.ContainsFunc(next.PhoneAddrs, func(o network.PhoneAddr) bool { return o.Name == name }) {
				next.PhoneAddrs[i].Name = name
			}
		}
		for i, a := range next.PhoneAddrs {
			if _, in := next.Device(a.Device); in && a.Name == "" && network.PortNameOK(a.Port) {
				next.PhoneAddrs[i].Name = PhoneNameFor(a.Port, kakels[a.Device], next.PhoneAddrs)
			}
		}
		return true, nil
	})
	return err
}

// KeepPhoneName keeps name as what phones call the address a once names
// are on, "" for nothing. While they are off no relay is told it.
func (m *Member) KeepPhoneName(a network.PhoneAddr, name string) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	set, _ := m.PhoneSettings()
	set.Names = slices.DeleteFunc(slices.Clone(set.Names), func(k KeptPhoneName) bool {
		return k.Addr == a.Addr && k.Device == a.Device && k.Port == a.Port
	})
	if name != "" {
		set.Names = append(set.Names, KeptPhoneName{Addr: a.Addr, Device: a.Device, Port: a.Port, Name: name})
	}
	set.keepNames(r.PhoneAddrs)
	return m.SetPhoneSettings(set)
}

// PhoneNameFor is a name phones can look up for the port port of the
// kakel called kakel, as t3.desktop.kakel for T3 Code on desktop: the
// first word of the port's name, then the kakel's. One taken in addrs
// has a number after its first word.
func PhoneNameFor(port, kakel string, addrs []network.PhoneAddr) string {
	first, _, _ := strings.Cut(phoneLabel(port, "port"), "-")
	on := phoneLabel(kakel, "kakel")
	name := first + "." + on + ".kakel"
	for n := 2; slices.ContainsFunc(addrs, func(a network.PhoneAddr) bool { return a.Name == name }); n++ {
		name = fmt.Sprintf("%s-%d.%s.kakel", first, n, on)
	}
	return name
}

// phoneLabel is s as one label of a DNS name: lower-case letters and
// digits, a hyphen for each run of anything else, at most 50 bytes, or
// other when nothing is left.
func phoneLabel(s, other string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		if b.Len() >= 50 {
			break
		}
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteRune(c)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	if out := strings.Trim(b.String(), "-"); out != "" {
		return out
	}
	return other
}

// ErrPhoneAddrsChanged says the address map is no longer the one the
// caller edited.
var ErrPhoneAddrsChanged = errors.New("another kakel changed what phones can open meanwhile: look at it again, then save")

// phoneStartName is the name of the start page in the tunnel, which no
// address may take.
const phoneStartName = "start.kakel"

// NoWireGuard says that what can't be reached by phones, as the relay
// called relay, which would carry it, runs no WireGuard, and what to do.
func NoWireGuard(relay, what string) error {
	return fmt.Errorf("%s doesn't run WireGuard yet, so no phone could reach %s. Start %s's hub with -wireguard-listen, then add the address",
		relay, what, relay)
}

// relayName is what the user calls the relay rl of r (RelayNames).
func (m *Member) relayName(r *network.Roster, rl network.Relay) string {
	if i := slices.IndexFunc(r.Relays, func(x network.Relay) bool { return x.Address == rl.Address }); i >= 0 {
		return r.RelayNames()[i]
	}
	return network.RelayName(rl)
}

// CheckPhoneAddr says what is wrong with the map entry a, whichever
// relays carry it, nil when nothing is. It checks what readers check
// (network.LivePhoneAddrs), not the kakel it names: an entry may name a
// kakel no longer in the network, which leaves it dead.
func CheckPhoneAddr(a network.PhoneAddr) error {
	what := a.Port
	if what == "" {
		what = "the address"
	}
	ip := a.Addr.Addr()
	switch {
	case !a.Addr.IsValid():
		return fmt.Errorf("give %s an address and port, as 10.98.99.2:3773", what)
	case !network.PortNameOK(a.Port):
		return fmt.Errorf("name the port at %s in 1 to 64 bytes, as T3 Code", a.Addr)
	case !ip.Is4() || !network.ServiceAddrOK(netip.AddrPortFrom(ip, 1)):
		return fmt.Errorf("%s is at %s, outside 10.98.99.2 to 10.98.99.254: phones open services only there", what, ip)
	case a.Addr.Port() == 0:
		return fmt.Errorf("give %s at %s a port", what, ip)
	case a.Addr.Port() == 53:
		return fmt.Errorf("port 53 is the tunnel's name server: give %s another port", what)
	case a.Addr.Port() == 443:
		return fmt.Errorf("port 443 is kept for HTTPS: give %s another port", what)
	case !network.PhoneNameOK(a.Name):
		return fmt.Errorf("%q isn't a name phones can look up: use lower-case letters, digits and hyphens, ending in .kakel", a.Name)
	case a.Name == phoneStartName:
		return fmt.Errorf("%s is the start page's name: give %s another", phoneStartName, what)
	}
	return nil
}

// PhoneAddrsWithout is addrs with the WireGuard key key out of every
// address's Via, in a copy: a relay that left the network carries none of
// them when it comes back.
func PhoneAddrsWithout(addrs []network.PhoneAddr, key []byte) []network.PhoneAddr {
	out := slices.Clone(addrs)
	for i, a := range out {
		if len(key) > 0 && a.Via != nil {
			out[i].Via = slices.DeleteFunc(slices.Clone(a.Via), func(k []byte) bool { return bytes.Equal(k, key) })
		}
	}
	return out
}

// phoneRelayGone takes a relay that leaves the network, or comes back to
// it, off those that carry new addresses, if it is one: by its WireGuard
// key key, and by its address addr, "" to leave that.
func (m *Member) phoneRelayGone(key []byte, addr string) error {
	set, ok := m.PhoneSettings()
	if !ok {
		return nil
	}
	via := slices.DeleteFunc(slices.Clone(set.Via), func(k []byte) bool { return len(key) > 0 && bytes.Equal(k, key) })
	relays := slices.DeleteFunc(slices.Clone(set.Relays), func(r string) bool { return addr != "" && r == addr })
	if len(via) == len(set.Via) && len(relays) == len(set.Relays) {
		return nil
	}
	if via == nil {
		// Chosen, and gone: not as if none was ever chosen.
		via = [][]byte{}
	}
	set.Via, set.Relays = via, relays
	return m.SetPhoneSettings(set)
}

// checkPhoneAddr is CheckPhoneAddr, and says what is wrong with the
// relays that carry a.
func (m *Member) checkPhoneAddr(r *network.Roster, a network.PhoneAddr) error {
	if err := CheckPhoneAddr(a); err != nil {
		return err
	}
	what := a.Port
	wg := r.WireGuardRelays()
	for _, k := range a.Via {
		if slices.ContainsFunc(wg, func(rl network.Relay) bool { return bytes.Equal(rl.WireGuard.Key, k) }) {
			return nil
		}
	}
	if len(a.Via) == 0 {
		return fmt.Errorf("tick a hub to carry %s at %s: no hub carries it now", what, a.Addr)
	}
	if len(wg) == 0 && len(r.Relays) > 0 {
		return NoWireGuard(m.relayName(r, r.Relays[0]), what)
	}
	var names []string
	for _, rl := range wg {
		names = append(names, m.relayName(r, rl))
	}
	return fmt.Errorf("none of the hubs ticked for %s runs WireGuard in the network, so no phone could reach it: tick %s",
		what, strings.Join(names, " or "))
}

// samePhoneAddr reports whether a and b are the same entry, every field
// alike.
func samePhoneAddr(a, b network.PhoneAddr) bool {
	return a.Addr == b.Addr && a.Device == b.Device && a.Port == b.Port && a.Name == b.Name &&
		slices.EqualFunc(a.Via, b.Via, bytes.Equal) && bytes.Equal(a.Unknown, b.Unknown)
}

// SetPhoneAddrs makes addrs the network's address map, signed with
// admin. Each entry's Via is taken as given. An entry the roster has
// already, every field alike, is kept as it is; each other one is
// checked as checkPhoneAddr says, and for a name another entry has. The
// whole map is checked for an address and port used twice, and for more
// than network.MostPhoneAddrs entries when it grows: a map another kakel
// left odd can still be made smaller. base is the map the caller edited, as it read it: when the
// roster's map is no longer base, another admin changed it meanwhile,
// so nothing is saved and SetPhoneAddrs says so.
func (m *Member) SetPhoneAddrs(ctx context.Context, admin ed25519.PrivateKey, base, addrs []network.PhoneAddr) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	if len(addrs) > network.MostPhoneAddrs && len(addrs) > len(base) {
		return fmt.Errorf("the network takes %d addresses at most, not %d", network.MostPhoneAddrs, len(addrs))
	}
	held := func(a network.PhoneAddr) bool {
		return slices.ContainsFunc(base, func(b network.PhoneAddr) bool { return samePhoneAddr(a, b) })
	}
	at := map[netip.AddrPort]bool{}
	for i, a := range addrs {
		if a.Name != "" && !held(a) {
			for j, b := range addrs {
				if i != j && a.Name == b.Name {
					return fmt.Errorf("two addresses are called %s: give each its own name", a.Name)
				}
			}
		}
		if !a.Addr.IsValid() {
			continue // checkPhoneAddr refuses it in words of its own
		}
		k := netip.AddrPortFrom(a.Addr.Addr().Unmap().WithZone(""), a.Addr.Port())
		if at[k] {
			return fmt.Errorf("two services are at %s: give each its own address or port", k)
		}
		at[k] = true
	}
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		// Our own change, pushed on an earlier pass whose answer was
		// lost, is already there.
		if slices.EqualFunc(next.PhoneAddrs, addrs, samePhoneAddr) {
			return false, nil
		}
		if !slices.EqualFunc(base, next.PhoneAddrs, samePhoneAddr) {
			return false, ErrPhoneAddrsChanged
		}
		for _, a := range addrs {
			if slices.ContainsFunc(next.PhoneAddrs, func(b network.PhoneAddr) bool { return samePhoneAddr(a, b) }) {
				continue
			}
			if err := m.checkPhoneAddr(next, a); err != nil {
				return false, err
			}
		}
		if slices.EqualFunc(next.PhoneAddrs, addrs, samePhoneAddr) {
			return false, nil
		}
		next.PhoneAddrs = nil
		for _, a := range addrs {
			c := a
			c.Via = nil
			for _, k := range a.Via {
				c.Via = append(c.Via, slices.Clone(k))
			}
			if c.Via == nil {
				c.Via = [][]byte{}
			}
			c.Unknown = slices.Clone(a.Unknown)
			next.PhoneAddrs = append(next.PhoneAddrs, c)
		}
		return true, nil
	})
	return err
}

// CheckHost says what is wrong with a relay's endpoint host for phones:
// a name or an address, without a port.
func CheckHost(host string) error {
	if host == "" {
		return nil
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}
	bad := fmt.Errorf("%q isn't a host name or address: give it without a port, as home.example.net", host)
	if len(host) > 253 {
		return bad
	}
	for _, l := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return bad
		}
		for _, c := range l {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return bad
			}
		}
	}
	return nil
}

// SetRelayWireGuard writes the WireGuard key, port and endpoint host of
// the relay at addr into the roster, in a version of its own, signed
// with admin: before any phone or address needs them. Called again for
// the same key, it changes the port or host. A relay whose key in the
// roster is another takes ChangeRelayWireGuard.
//
// A key new to the roster carries nothing yet. An address that names it
// already was ticked before the relay was last removed, by a kakel that
// left the key there: it is taken off in the same version, and off the
// relays that carry new addresses before it.
func (m *Member) SetRelayWireGuard(ctx context.Context, admin ed25519.PrivateKey, addr string, wg network.RelayWG) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	if err := checkWGKey(wg.Key); err != nil {
		return err
	}
	if wg.Port < 1 || wg.Port > 65535 {
		return fmt.Errorf("%d is no UDP port: give one from 1 to 65535", wg.Port)
	}
	if err := CheckHost(wg.Host); err != nil {
		return err
	}
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		i := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == addr })
		if i < 0 {
			return false, fmt.Errorf("the roster lists no hub at %s", network.Relay{Address: addr}.Where())
		}
		rl := &next.Relays[i]
		if rl.WireGuard != nil && len(rl.WireGuard.Key) > 0 && !bytes.Equal(rl.WireGuard.Key, wg.Key) {
			return false, fmt.Errorf("the hub at %s has another WireGuard key in the network: say its key changed instead", rl.Where())
		}
		if rl.WireGuard == nil || !bytes.Equal(rl.WireGuard.Key, wg.Key) {
			if who := wgKeyUsed(next, wg.Key); who != "" {
				return false, fmt.Errorf("that WireGuard key is %s's already", who)
			}
			if err := m.phoneRelayGone(wg.Key, ""); err != nil {
				return false, err
			}
			next.PhoneAddrs = PhoneAddrsWithout(next.PhoneAddrs, wg.Key)
		}
		if rl.WireGuard != nil && bytes.Equal(rl.WireGuard.Key, wg.Key) && rl.WireGuard.Port == wg.Port && rl.WireGuard.Host == wg.Host {
			return false, nil
		}
		set := network.RelayWG{Key: slices.Clone(wg.Key), Port: wg.Port, Host: wg.Host}
		if rl.WireGuard != nil {
			set.Unknown = slices.Clone(rl.WireGuard.Unknown)
		}
		rl.WireGuard = &set
		return true, nil
	})
	if err != nil {
		return err
	}
	// Chosen for new addresses before it had a key: it goes by its key now.
	if set, ok := m.PhoneSettings(); ok && slices.Contains(set.Relays, addr) {
		set.Relays = slices.DeleteFunc(slices.Clone(set.Relays), func(r string) bool { return r == addr })
		set.Via = append(slices.Clone(set.Via), slices.Clone(wg.Key))
		if err := m.SetPhoneSettings(set); err != nil {
			log.Printf("network: keep that the hub at %s carries new phone addresses: %v", m.whereIs(addr), err)
		}
	}
	return nil
}

// ChangeRelayWireGuard puts key in place of the WireGuard key of the
// relay at addr, and port in place of its UDP port, 0 to keep that, in
// one roster version signed with admin: the relay's own, and the same key
// in every address's Via, each address's other relays kept. It is for a
// relay whose key was lost or replaced: every phone needs that relay's
// code again after.
func (m *Member) ChangeRelayWireGuard(ctx context.Context, admin ed25519.PrivateKey, addr string, key []byte, port int) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	if err := checkWGKey(key); err != nil {
		return err
	}
	if port < 0 || port > 65535 {
		return fmt.Errorf("%d is no UDP port: give one from 1 to 65535", port)
	}
	var old []byte
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		old = nil
		i := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == addr })
		if i < 0 {
			return false, fmt.Errorf("the roster lists no hub at %s", network.Relay{Address: addr}.Where())
		}
		rl := &next.Relays[i]
		if rl.WireGuard == nil {
			return false, fmt.Errorf("the hub at %s has no WireGuard key in the network yet: add it to the network first", rl.Where())
		}
		if bytes.Equal(rl.WireGuard.Key, key) {
			return false, nil
		}
		old = rl.WireGuard.Key
		if who := wgKeyUsed(next, key); who != "" {
			return false, fmt.Errorf("that WireGuard key is %s's already", who)
		}
		rl.WireGuard.Key = slices.Clone(key)
		if port != 0 {
			rl.WireGuard.Port = port
		}
		for j := range next.PhoneAddrs {
			for k, v := range next.PhoneAddrs[j].Via {
				if bytes.Equal(v, old) {
					next.PhoneAddrs[j].Via[k] = slices.Clone(key)
				}
			}
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	// The relays new addresses start with name the relay by its key too.
	const again = "pick the hubs new programs start with again, in What your phones can open"
	set, ok := m.PhoneSettings()
	if !ok {
		return nil
	}
	changed := false
	for k, v := range set.Via {
		if old != nil && bytes.Equal(v, old) {
			set.Via[k], changed = slices.Clone(key), true
		}
	}
	if changed {
		if err := m.SetPhoneSettings(set); err != nil {
			return fmt.Errorf("the hub's new key is in the network, but the hubs new programs start with still name its old one: %s: %w", again, err)
		}
		return nil
	}
	// A run before this one changed the roster but not the record: say
	// so rather than leave a relay the network no longer has.
	r, err := m.Roster()
	if err != nil {
		return nil
	}
	for _, v := range set.Via {
		if !slices.ContainsFunc(r.Relays, func(x network.Relay) bool { return x.WireGuard != nil && bytes.Equal(x.WireGuard.Key, v) }) {
			return fmt.Errorf("the hubs new programs start with name a hub key the network no longer has: %s", again)
		}
	}
	return nil
}

// PhoneSettings is the network's phone settings record, and false when
// the local copy holds none.
func (m *Member) PhoneSettings() (PhoneSettingsBody, bool) {
	recs, _, err := m.Opened(network.KindPhoneSettings)
	if err != nil {
		return PhoneSettingsBody{}, false
	}
	want := PhoneSettingsID(m.Info.Network)
	for _, rec := range recs {
		var b PhoneSettingsBody
		if rec.ID == want && json.Unmarshal(rec.Body, &b) == nil {
			return b, true
		}
	}
	return PhoneSettingsBody{}, false
}

// SetPhoneSettings writes the network's phone settings record, for the
// next sync.
func (m *Member) SetPhoneSettings(b PhoneSettingsBody) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	for _, k := range b.Via {
		if err := checkWGKey(k); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return m.WriteShared(PhoneSettingsID(m.Info.Network), network.KindPhoneSettings, raw)
}
