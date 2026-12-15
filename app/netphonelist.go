package app

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// The list of phones (review/phones-plan.md, issue 11): how each phone
// stands, as the relays say every 15 seconds, and what its menu does:
// rename it, show its codes again, give it a new key, and remove it. And
// what a relay with another WireGuard key needs.

// The intents of the list of phones. ID is the phone's.
type (
	// NetworkPhoneRename asks for another name for the phone.
	NetworkPhoneRename struct{ ID string }
	// NetworkPhoneCodes shows the phone's codes again, on the kakel whose
	// secrets keep its key.
	NetworkPhoneCodes struct{ ID string }
	// NetworkPhoneNewKey gives the phone a new key, after asking, and shows
	// its new codes.
	NetworkPhoneNewKey struct{ ID string }
	// NetworkPhoneRemove takes the phone off the network, after asking.
	NetworkPhoneRemove struct{ ID string }
	// NetworkRelayKeyChanged puts the WireGuard key the relay at Relay has
	// now in the network, in place of the one it had, after asking.
	NetworkRelayKeyChanged struct{ Relay string }
)

// phoneListHere is what the list of phones holds, on the program's
// goroutine.
type phoneListHere struct {
	// tidying says phoneTidy is writing records, and again that it was
	// asked for meanwhile.
	tidying, again bool
	// seen are the phones' last handshakes, by phone ID, kept on disk;
	// seenErr is the last failure to keep them, logged once.
	seen    map[string]phoneSeen
	seenErr string
	// heard are the relays that said how the phones stand since their
	// control socket opened.
	heard map[string]bool
	// shakes are the phones' last handshakes with each relay, by phone ID
	// and the relay's address.
	shakes map[string]map[string]int64
	// from is where each phone last came in from at each relay, as the
	// Window Log has it, and said when a phone's last line was.
	from map[string]map[string]string
	said map[string]time.Time
	// lost are the public keys found missing from this kakel's secrets, by
	// phone ID.
	lost map[string]string
	// gone are the phones this kakel saw leave the network.
	gone map[string]bool
	// making are the phones being given a new key now.
	making map[string]bool
	// queue are the phones whose new codes show next, each once the codes
	// before are done.
	queue []phoneNew
}

// phoneSeen is a phone's last handshake: with which of its keys, at which
// relay, by address, where it came from, and when, in Unix seconds:
// Handshake by the relay's clock, which tells one handshake from the next,
// and At by this computer's, which the row shows and no relay's clock
// puts in the future.
type phoneSeen struct {
	Key       string `json:"key"`
	Relay     string `json:"relay"`
	Endpoint  string `json:"endpoint,omitempty"`
	Handshake int64  `json:"handshake"`
	At        int64  `json:"at"`
}

// phoneNew is a key made for a phone: its private half, which prints as
// nothing, its public half, and its item in the secrets.
type phoneNew struct {
	id, name, item string
	private        NetPhoneText
	public         []byte
}

// phonesSeenFile keeps the phones' last handshakes, in the network's
// folder, so a relay or a kakel started again doesn't call a phone never
// connected.
const phonesSeenFile = "phones-seen.json"

func loadPhoneSeen(m *netmember.Member) map[string]phoneSeen {
	out := map[string]phoneSeen{}
	b, err := os.ReadFile(filepath.Join(m.Dir, phonesSeenFile))
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("network: %s can't be read, so when your phones last connected is forgotten: %v", phonesSeenFile, err)
	}
	if err != nil || out == nil {
		return map[string]phoneSeen{}
	}
	return out
}

func (a *app) savePhoneSeen() {
	m, l := a.net.m, &a.net.phoneList
	if m == nil {
		return
	}
	b, err := json.Marshal(l.seen)
	if err == nil {
		err = netmember.WriteWhole(filepath.Join(m.Dir, phonesSeenFile), b)
	}
	switch {
	case err == nil:
		l.seenErr = ""
	case err.Error() != l.seenErr:
		l.seenErr = err.Error()
		log.Printf("network: couldn't keep when your phones last connected: %v", err)
	}
}

// phoneGiveKey and phoneTakeAway sign a phone's new key, and the phone
// off the network. Tests swap them to lose the relay's answer.
var (
	phoneGiveKey  = (*netmember.Member).NewPhoneKey
	phoneTakeAway = (*netmember.Member).RemovePhone
)

// phoneKeyText is a WireGuard key as the WireGuard app writes it.
func phoneKeyText(key []byte) string { return base64.StdEncoding.EncodeToString(key) }

// phoneKeyShort is the start and end of the key of the phone called name,
// after the name. A key too short to cut is left out: it is none.
func phoneKeyShort(name string, key []byte) string {
	k := phoneKeyText(key)
	if len(k) < 12 {
		return name
	}
	return name + " · " + k[:5] + "…" + k[len(k)-4:]
}

// phoneStatus takes what the relay at addr said of the phones, at now,
// and returns what is about phones of the network with the keys they have
// now.
func (a *app) phoneStatus(addr string, phones []relay.PhoneStatus, now time.Time) []relay.PhoneStatus {
	r, l := a.net.roster, &a.net.phoneList
	if r == nil || !slices.ContainsFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == addr }) {
		return nil
	}
	if l.seen == nil {
		l.seen = map[string]phoneSeen{}
	}
	if l.heard == nil {
		l.heard, l.shakes = map[string]bool{}, map[string]map[string]int64{}
		l.from, l.said = map[string]map[string]string{}, map[string]time.Time{}
	}
	l.heard[addr] = true
	var out []relay.PhoneStatus
	changed := false
	for _, st := range phones {
		p, in := r.Phone(st.ID)
		key := phoneKeyText(p.WireGuard)
		if !in || st.Key != "" && st.Key != key {
			continue // Of a phone gone, or of a key it has no more.
		}
		out = append(out, st)
		if st.Handshake <= 0 {
			continue
		}
		if l.shakes[st.ID] == nil {
			l.shakes[st.ID], l.from[st.ID] = map[string]int64{}, map[string]string{}
		}
		// A relay tells of one handshake until the next.
		told := l.shakes[st.ID][addr] == st.Handshake
		l.shakes[st.ID][addr] = st.Handshake
		a.phoneFrom(p, addr, st.Endpoint, now)
		// The relay's clock may be ahead of this one's: then the handshake
		// was as it is first heard of, and stays there.
		is := phoneSeen{Key: key, Relay: addr, Endpoint: st.Endpoint, Handshake: st.Handshake, At: min(st.Handshake, now.Unix())}
		was := l.seen[st.ID]
		same := was.Key == key && was.Relay == addr
		if same && was.Handshake == is.Handshake {
			is.At = was.At
		}
		// One relay tells its newest, even when its clock was set back.
		if is != was && (was.Key != key || same || !same && !told && is.At > was.At) {
			l.seen[st.ID], changed = is, true
		}
	}
	if changed {
		a.savePhoneSeen()
	}
	return out
}

// phoneFrom logs that the phone p comes in at the relay at addr from
// another address than before. A phone has one line a minute at most: what
// changed meanwhile is in the next.
func (a *app) phoneFrom(p network.Phone, addr, from string, now time.Time) {
	l := &a.net.phoneList
	was, known := l.from[p.ID][addr]
	if from == "" || from == was {
		return
	}
	if !known {
		l.from[p.ID][addr] = from
		return
	}
	if at, ok := l.said[p.ID]; ok && now.Sub(at) < phoneLogEvery {
		return
	}
	l.from[p.ID][addr], l.said[p.ID] = from, now
	log.Printf("network: the phone %s now reaches %s from %s, and from %s before", a.phoneNameOf(p.ID), a.phoneRelayName(addr), phoneAddrSaid(from), phoneAddrSaid(was))
}

// phoneSeenState fills in how the phone p stands.
func (a *app) phoneSeenState(n *NetPhone, p network.Phone) {
	l, key := &a.net.phoneList, phoneKeyText(p.WireGuard)
	n.Lost = n.Lost || l.lost[p.ID] == key
	if n.Status = a.net.info.Role == network.RoleAdmin; !n.Status {
		return
	}
	if seen := l.seen[p.ID]; seen.Key == key {
		n.Through, n.Handshake, n.Endpoint = a.phoneRelayName(seen.Relay), time.Unix(seen.At, 0), seen.Endpoint
	} else {
		n.NewKey = seen.Handshake > 0
	}
	for _, rl := range a.net.roster.WireGuardRelays() {
		if !l.heard[rl.Address] {
			n.Unheard = append(n.Unheard, a.phoneRelayName(rl.Address))
		}
	}
}

// phonesChanged follows the change from the roster was: a phone gone is
// forgotten, and codes shown that no longer open anything are put away.
func (a *app) phonesChanged(was *network.Roster) {
	r, l := a.net.roster, &a.net.phoneList
	if was != nil {
		for _, p := range was.Phones {
			if _, in := r.Phone(p.ID); !in {
				if l.gone == nil {
					l.gone = map[string]bool{}
				}
				l.gone[p.ID] = true
				delete(l.shakes, p.ID)
				delete(l.from, p.ID)
				delete(l.said, p.ID)
			}
		}
	}
	for _, p := range r.Phones {
		delete(l.gone, p.ID)
	}
	dropped := false
	for id := range l.seen {
		if _, in := r.Phone(id); !in {
			delete(l.seen, id)
			dropped = true
		}
	}
	if dropped {
		a.savePhoneSeen()
	}
	if add := a.net.adding; add != nil && (add.show || add.step > 0) {
		p, in := r.Phone(add.phone.ID)
		switch {
		case !in:
			a.phoneDone()
			a.failed("These codes no longer work", add.name+" was removed from "+netName(a.net.info)+" on another kakel.")
		case !bytes.Equal(p.WireGuard, add.phone.WireGuard):
			a.phoneDone()
			a.failed("These codes no longer work", add.name+" was given a new key on another kakel, which shows its new codes.")
		}
		a.phoneShowQueued()
	}
}

// phoneNameOf is what the phone id is called.
func (a *app) phoneNameOf(id string) string {
	if n := a.net.phoneNames[id].Name; n != "" {
		return n
	}
	return "phone " + network.IDPrefix(id)
}

// phoneMakes reports whether the phone id is being added, or given a new
// key, this moment.
func (a *app) phoneMakes(id string) bool {
	return id != "" && (id == a.net.phoneMaking || a.net.phoneList.making[id])
}

// phoneActs reports whether the phone id may be changed now, and says why
// not under what.
func (a *app) phoneActs(what, id string) (network.Phone, bool) {
	m, r := a.net.m, a.net.roster
	if m == nil || r == nil || !m.Joined() || a.net.info.AdminItem == "" {
		a.failed(what, "Only a laptop or desktop holding the network's admin key does that.")
		return network.Phone{}, false
	}
	p, in := r.Phone(id)
	switch {
	case !in:
		a.failed(what, "The phone is not in the network any more.")
	case a.net.adding != nil:
		a.failed(what, "Close the codes shown first.")
	case a.net.busy != "":
		a.failed(what, "Wait for this to finish first: "+strings.TrimSuffix(a.net.busy, "…")+".")
	case a.net.sweeping && a.phoneCutShort(id):
		a.failed(what, "kakel is taking it off the network now, as adding it was cut short.")
	default:
		return p, true
	}
	return p, false
}

// phonePublic is the public half of the private key private, nil for a
// text that is no key.
func phonePublic(private string) []byte {
	raw, err := base64.StdEncoding.DecodeString(private)
	if err != nil {
		return nil
	}
	k, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return nil
	}
	return k.PublicKey().Bytes()
}

// phoneItemKey is the public half of the key in the item id of v, nil
// when it can't be read.
func phoneItemKey(v *secrets.Vault, id string) []byte {
	private, err := v.SecretUnasked(id)
	if err != nil {
		return nil
	}
	return phonePublic(private)
}

// phoneItems are the keys v holds for the phone id of this network.
func (a *app) phoneItems(v *secrets.Vault, id string) []secrets.Item {
	items, err := v.Items()
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(items, func(it secrets.Item) bool {
		return it.Kind != secrets.PhoneKey || it.Phone != id || it.Network != a.net.info.Network
	})
}

// phoneTidy has the phones' keys in v and their records agree: a key
// that its phone has now is kept here, as the record then says, and is
// called what the phone is. They part when the phone is renamed on
// another kakel, this one stops between the two, or its own keys were
// replaced, which gives it another device ID. A phone is taken when this
// kakel made its key, or when nobody else keeps it: no kakel still in the
// network is said to, nor made the key of a phone with no keeper named.
// Of two kakels with copies of one key, the one its record names stays.
func (a *app) phoneTidy(m *netmember.Member, v *secrets.Vault) {
	if a.net.busy != "" || a.net.adding != nil {
		return
	}
	if a.net.phoneList.tidying {
		a.net.phoneList.again = true
		return
	}
	self := a.net.info.Device
	type kept struct {
		id, name string
		key      []byte
		made     bool
	}
	var keep []kept
	// Until a relay gave its records, one may be on its way.
	synced := false
	for _, h := range a.net.relays {
		synced = synced || h.synced
	}
	for _, p := range a.net.roster.Phones {
		b, named := a.net.phoneNames[p.ID]
		if !named && !synced || a.phoneMakes(p.ID) {
			continue
		}
		for _, it := range a.phoneItems(v, p.ID) {
			if !bytes.Equal(phoneItemKey(v, it.ID), p.WireGuard) {
				continue
			}
			// A key made here can't be one that another kakel keeps, unless
			// its record is about this very key: then both have a copy.
			made, name := it.Device == self && !b.KeyIs(p.WireGuard), b.Name
			keeper := b.KeptBy
			if keeper == "" {
				keeper = it.Device
			}
			if _, here := a.net.roster.Device(keeper); here && keeper != self && !made {
				continue
			}
			if name == "" {
				name = strings.TrimPrefix(it.Name, phoneKeyName(""))
			}
			if b.KeptBy != self {
				keep = append(keep, kept{id: p.ID, name: name, key: p.WireGuard, made: made})
			}
			if was := it; name != "" {
				it.Name, it.Notes, it.Device = phoneKeyName(name), phoneKeyNotes(name), self
				if it.Name == was.Name && it.Notes == was.Notes && it.Device == was.Device {
					continue
				}
				if _, err := v.PutDetails(it); err != nil {
					log.Printf("network: call the key of the phone %s what the phone is: %v", name, err)
				}
			}
		}
	}
	if len(keep) == 0 {
		return
	}
	a.net.phoneList.tidying, a.net.phoneList.again = true, false
	wrote := false
	a.netStep(func(context.Context) error {
		var errs []error
		for _, k := range keep {
			w, err := m.KeepPhone(k.id, k.key, k.name, k.made)
			wrote, errs = wrote || w && err == nil, append(errs, err)
		}
		return errors.Join(errs...)
	}, func(err error) {
		again := a.net.phoneList.again
		a.net.phoneList.tidying, a.net.phoneList.again = false, false
		if err != nil {
			log.Printf("network: say which phones' keys this kakel keeps: %v", err)
		}
		a.phoneRosterNow(m)
		// Only what was written: each sync comes back here, at times with
		// what was known before it, and would start the next.
		if wrote {
			a.phoneSend(m)
		}
		if again && a.net.m == m && a.secrets == v && !v.Locked() {
			a.phoneTidy(m, v)
		}
	})
}

// phoneKeyNotes is what the key of the phone called name says it is for.
func phoneKeyNotes(name string) string { return "Opens your network to the phone " + name + "." }

// phoneSend sends what was written here to the relays.
func (a *app) phoneSend(m *netmember.Member) {
	if a.net.m == m && a.net.ctx != nil {
		go a.netRefresh(a.net.ctx, m, nil, 0)
	}
}

// phoneKeyMake makes a key for the phone id, called name, and keeps it in
// v, as made by this kakel.
func (a *app) phoneKeyMake(v *secrets.Vault, id, name string) (phoneNew, error) {
	key, err := netmember.NewWireGuardKey()
	if err != nil {
		return phoneNew{}, err
	}
	private := base64.StdEncoding.EncodeToString(key.Bytes())
	it, err := v.Put(secrets.Item{Name: phoneKeyName(name), Kind: secrets.PhoneKey, Phone: id, Network: a.net.info.Network, Device: a.net.info.Device,
		Notes: phoneKeyNotes(name)}, private)
	if err != nil {
		return phoneNew{}, err
	}
	return phoneNew{id: id, name: name, item: it.ID, private: HidePhoneText(private), public: key.PublicKey().Bytes()}, nil
}

// phoneItemsOff takes the items out of the secrets. Those it can't, as
// the secrets are locked again, the next clean-up takes out.
func (a *app) phoneItemsOff(name string, items []string) {
	v := a.secrets
	if len(items) == 0 {
		return
	}
	if v == nil || v.Locked() {
		log.Printf("network: an old key of the phone %s stays in your secrets until you next unlock them", name)
		return
	}
	for _, id := range items {
		if err := v.Remove(id); err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
			log.Printf("network: take an old key of the phone %s out of your secrets: %v", name, err)
		}
	}
	a.showVault()
}

// phoneOldItems are the keys this kakel made for the phone id, but the
// item keep.
func (a *app) phoneOldItems(id, keep string) []string {
	v := a.secrets
	if v == nil || v.Locked() {
		return nil
	}
	var out []string
	for _, it := range a.phoneItems(v, id) {
		if it.ID != keep && it.Device == a.net.info.Device {
			out = append(out, it.ID)
		}
	}
	return out
}

// phoneSettle takes out the note that the phone id was being added: it is
// in use, or gone.
func (a *app) phoneSettle(m *netmember.Member, id string) {
	if err := m.PhoneSettled(id); err != nil {
		log.Printf("network: the phones being added: %v", err)
	}
	a.phoneNotes()
}

// phoneRename asks for another name, until it is one the phone may have.
func (a *app) phoneRename(id string) {
	if _, ok := a.phoneActs("Couldn't rename the phone", id); !ok {
		return
	}
	name := a.phoneNameOf(id)
	go a.phoneRenameAsk(id, name, Ask{Title: "Rename " + name, Prompts: []string{"Name, as pixel"}, Values: []string{name}, Yes: "Rename", Icon: "smartphone",
		Text: "The name is for your kakels. The phone itself, and its tunnels, stay as they are."})
}

func (a *app) phoneRenameAsk(id, was string, q Ask) {
	ans, err := a.ask(a.ctx, q)
	if err != nil || !ans.Yes || len(ans.Answers) == 0 {
		return
	}
	a.events <- func() {
		what, name := "Couldn't rename "+was, strings.TrimSpace(ans.Answers[0])
		if name == was {
			return
		}
		if _, ok := a.phoneActs(what, id); !ok {
			return
		}
		m := a.net.m
		a.net.busy = "Renaming " + was + "…"
		a.netStep(func(context.Context) error { return m.RenamePhone(id, name) }, func(err error) {
			a.net.busy = ""
			if err != nil {
				log.Printf("network: rename the phone %s: %v", was, err)
				q.Problem, q.Values = capital(err.Error())+".", []string{ans.Answers[0]}
				go a.phoneRenameAsk(id, was, q)
				return
			}
			log.Printf("network: the phone %s is called %s now", was, name)
			a.phoneRosterNow(m)
			if v := a.secrets; a.net.m == m && v != nil && !v.Locked() {
				a.phoneTidy(m, v)
				a.showVault()
			}
			a.phoneSend(m)
		})
		a.showNetwork()
	}
}

// phoneCodesAgain shows the codes of the phone id again, its key read
// from the secrets. It signs nothing.
func (a *app) phoneCodesAgain(id string) {
	name := a.phoneNameOf(id)
	what := "Couldn't show " + name + "'s codes"
	if _, ok := a.phoneActs(what, id); !ok {
		return
	}
	m := a.net.m
	a.withSecrets(what, func(v *secrets.Vault) error {
		p, ok := a.phoneActs(what, id)
		if !ok || a.net.m != m {
			return nil
		}
		key := ""
		for _, it := range a.phoneItems(v, id) {
			private, err := v.Secret(it.ID)
			if err != nil {
				return err
			}
			if bytes.Equal(phonePublic(private), p.WireGuard) {
				key = private
			}
		}
		l := &a.net.phoneList
		if key == "" {
			if b := a.net.phoneNames[id]; b.KeptBy == a.net.info.Device {
				if l.lost == nil {
					l.lost = map[string]string{}
				}
				l.lost[id] = phoneKeyText(p.WireGuard)
			}
			a.showNetwork()
			return fmt.Errorf("%s's key is not in this kakel's secrets. Choose Give it a new key… from its menu: its tunnels work until then", name)
		}
		delete(l.lost, id)
		show := func() { a.phoneOpen(m, p, name, HidePhoneText(key), name+"'s codes", false) }
		if !a.phoneCutShort(id) {
			show()
			return nil
		}
		// Its adding was cut short: shown, it is in use, once every relay
		// has it, and the clean-up leaves it.
		a.net.phoneMaking = id
		a.net.busy = "Giving every relay " + name + "…"
		a.netStep(m.EveryRelayHolds, func(err error) {
			a.net.phoneMaking, a.net.busy = "", ""
			if err != nil {
				a.failed(what, capital(err.Error())+".")
				return
			}
			a.phoneSettle(m, id)
			if a.net.m == m && a.net.adding == nil {
				show()
			}
		})
		return nil
	})
}

// phoneOpen shows the codes of the phone p, which is in the network and
// has the private key key. It asks the relays first, and goes straight on
// to the codes when each is in order.
// With the Settings pane closed meanwhile, no code waits there to show:
// those of phones just given a new key are said to be missing.
func (a *app) phoneOpen(m *netmember.Member, p network.Phone, name string, key NetPhoneText, title string, rekeyed bool) {
	if a.paneOf(KindSettings) == "" {
		if rekeyed {
			a.phonesUnshown(name)
		}
		return
	}
	ctx, cancel := context.WithCancel(a.net.ctx)
	a.net.phoneAdds++
	add := &phoneAdding{seq: a.net.phoneAdds, ctx: ctx, cancel: cancel, turn: make(chan struct{}, 1), reached: map[string]bool{},
		phone: p, name: name, key: key, title: title, show: true, straight: true, rekeyed: rekeyed, known: map[string]int64{}}
	for addr, at := range a.net.phoneList.shakes[p.ID] {
		add.known[addr] = at
	}
	a.net.adding = add
	a.netProblem("phone", nil)
	a.phoneLook(add)
}

// phonesUnshown says that the codes of the phones called names, and of
// those waiting behind them, didn't show as Settings closed, and forgets
// those waiting. Their old keys are dead, so they have no tunnels until
// then.
func (a *app) phonesUnshown(names ...string) {
	l := &a.net.phoneList
	for _, n := range l.queue {
		names = append(names, n.name)
	}
	l.queue = nil
	switch len(names) {
	case 0:
	case 1:
		a.failed(names[0]+"'s new codes didn't show", "Settings was closed. Its tunnels are dead until it has them: choose Show the codes again… from its menu in Settings › Network › Phones.")
	default:
		a.failed("The new codes of "+wordsAnd(names)+" didn't show", "Settings was closed. Their tunnels are dead until they have them: choose Show the codes again… from each one's menu in Settings › Network › Phones.")
	}
}

// hasCode reports whether add, showing the codes of a phone in the
// network, has one for the relay pr: the network holds its key. A relay
// away has one too.
func (add *phoneAdding) hasCode(pr *phoneRelay) bool {
	if !add.show || !pr.rl.WireGuard.LiveWG() {
		return false
	}
	return pr.state == phoneIn || pr.state == phoneAway || pr.state == phoneNeedsHost && pr.held() != ""
}

// phoneInOrder reports whether there is nothing to say of the relays
// before the codes show.
func (a *app) phoneInOrder(add *phoneAdding) bool {
	some := false
	for _, pr := range add.relays {
		switch {
		case pr.state == phoneIn:
			some = true
		case pr.state != phoneNoWG || pr.rl.WireGuard.LiveWG():
			return false
		}
	}
	return some
}

// phoneShowCodes goes on from the first step of add to the first code.
func (a *app) phoneShowCodes(add *phoneAdding) {
	add.codes = nil
	for _, pr := range add.relays {
		if add.hasCode(pr) {
			add.codes = append(add.codes, pr.rl.Address)
		}
	}
	if len(add.codes) > 0 {
		add.step = 1
		log.Printf("network: shows the codes of the phone %s", add.name)
	}
}

// phoneStep goes on from a code of add to the next. After the last, the
// phone's record says whether its codes have the names.
func (a *app) phoneStep(add *phoneAdding) {
	add.step++
	m, r := a.net.m, a.net.roster
	if !add.show || add.step <= len(add.codes) || m == nil || r == nil || a.net.phoneNames[add.phone.ID].Names == r.PhoneNames {
		return
	}
	names := r.PhoneNames
	a.netStep(func(context.Context) error { return m.PhoneCodesMade(add.phone.ID, names) }, func(err error) {
		if err != nil {
			log.Printf("network: note that the codes of the phone %s were shown: %v", add.name, err)
			return
		}
		a.phoneRosterNow(m)
		a.phoneSend(m)
	})
}

// phoneShowQueued shows the codes of the next phone waiting, if any.
func (a *app) phoneShowQueued() {
	l := &a.net.phoneList
	for len(l.queue) > 0 && a.net.adding == nil && a.net.m != nil && a.net.roster != nil {
		n := l.queue[0]
		l.queue = l.queue[1:]
		if p, in := a.net.roster.Phone(n.id); in && bytes.Equal(p.WireGuard, n.public) {
			a.phoneOpen(a.net.m, p, n.name, n.private, n.name+"'s new codes", true)
		}
	}
}

// phoneNewKey asks, and then gives the phone id a new key, kept here.
func (a *app) phoneNewKey(id string) {
	name := a.phoneNameOf(id)
	what := "Couldn't give " + name + " a new key"
	if _, ok := a.phoneActs(what, id); !ok {
		return
	}
	m := a.net.m
	text := "Its old key stops working on " + a.phoneEveryRelay() + " at once, and its WireGuard tunnels go dead. kakel then shows its new codes, to scan with the phone. " +
		"It keeps its address, and reaches the same services."
	if b, known := a.net.phoneNames[id]; known && b.KeptBy != a.net.info.Device {
		text += "\n\nFrom then on this kakel keeps its key, and shows its codes."
	}
	go func() {
		ans, err := a.ask(a.ctx, Ask{Title: "Give " + name + " a new key?", Text: text, Yes: "Give it a new key", Icon: "key-round"})
		a.events <- func() {
			if err != nil || !ans.Yes || a.net.m != m {
				return
			}
			if _, ok := a.phoneActs(what, id); !ok {
				return
			}
			a.withSecrets(what, func(v *secrets.Vault) error {
				if _, ok := a.phoneActs(what, id); !ok || a.net.m != m {
					return nil
				}
				admin, err := a.netAdminKey(v)
				if err != nil {
					return err
				}
				n, err := a.phoneKeyMake(v, id, name)
				if err != nil {
					return err
				}
				a.phoneRekey(m, admin, n)
				return nil
			})
		}
	}()
}

// phoneEveryRelay is the network's relays with WireGuard, in a sentence.
func (a *app) phoneEveryRelay() string {
	switch n := len(a.net.roster.WireGuardRelays()); n {
	case 0, 1:
		return "the relay"
	case 2:
		return "both relays"
	}
	return "every relay"
}

// phoneHasKey reports whether the phone of n has the key n, as far as m
// knows.
func phoneHasKey(m *netmember.Member, n phoneNew) bool {
	r, err := m.Roster()
	if err != nil {
		return false
	}
	p, in := r.Phone(n.id)
	return in && bytes.Equal(p.WireGuard, n.public)
}

// phoneKeyAsked finds out, from every relay, what became of the key n,
// which m doesn't know its phone to have: taken says it has it, and unused
// that no phone does. With neither, nobody knows yet.
func phoneKeyAsked(ctx context.Context, m *netmember.Member, n phoneNew) (taken, unused bool) {
	unused = m.PhoneKeyUnused(ctx, n.public) == nil
	if taken = phoneHasKey(m, n); !taken {
		return false, unused
	}
	if _, err := m.KeepPhone(n.id, n.public, n.name, true); err != nil {
		// The next clean-up says it (phoneTidy).
		log.Printf("network: say that this kakel keeps the key of the phone %s: %v", n.name, err)
	}
	return true, false
}

// phoneRekey signs the key n for its phone, has every relay take it, and
// shows the codes. A key the network doesn't take goes out of the secrets
// again, once every relay says it doesn't hold it, or at once when none
// was ever sent it.
func (a *app) phoneRekey(m *netmember.Member, admin ed25519.PrivateKey, n phoneNew) {
	a.net.phoneMaking = n.id
	a.net.busy = "Giving " + n.name + " a new key…"
	a.showNetwork()
	var taken, unused, certain bool
	var behind error
	a.netStep(func(ctx context.Context) error {
		err := phoneGiveKey(m, ctx, admin, n.id, n.public)
		switch taken = phoneHasKey(m, n); {
		case taken:
		case netmember.MayStand(err):
			// The answer may be what was lost: asked again, the relays say.
			if taken, unused = phoneKeyAsked(ctx, m, n); taken {
				err = nil
			}
		default:
			unused, certain = true, true
		}
		if taken {
			behind = m.EveryRelayHolds(ctx)
		}
		return err
	}, func(err error) {
		a.net.phoneMaking, a.net.busy = "", ""
		a.phoneRosterNow(m)
		if !taken {
			why := "The relay gave no answer"
			if err != nil {
				why = capital(err.Error())
			}
			if unused {
				a.phoneItemsOff(n.name, []string{n.item})
				still := ". Its old key still works."
				if certain {
					still = ". Nothing was changed: its old key still works."
				}
				a.failed("Couldn't give "+n.name+" a new key", why+still)
				return
			}
			a.failed("Not known yet whether "+n.name+" has a new key", why+". kakel keeps the new key in your secrets until every relay says whether it has it.")
			return
		}
		log.Printf("network: gave the phone %s a new key, which this kakel keeps", n.name)
		a.phoneSettle(m, n.id)
		delete(a.net.phoneList.lost, n.id)
		if err != nil {
			a.failed("Gave "+n.name+" a new key, with trouble", capital(err.Error())+".")
		}
		if behind != nil {
			a.failed(n.name+"'s old key still works on a relay", phoneBehindWords(behind)+" Until it does, the old key works there, and the new code for it doesn't.")
		} else {
			a.phoneItemsOff(n.name, a.phoneOldItems(n.id, n.item))
		}
		a.phoneSend(m)
		if a.net.m == m {
			a.net.phoneList.queue = append([]phoneNew{n}, a.net.phoneList.queue...)
			a.phoneShowQueued()
		}
	})
}

// phoneBehindWords says which relays didn't take a change, a sentence
// each.
func phoneBehindWords(err error) string {
	var out []string
	for _, line := range strings.Split(err.Error(), "\n") {
		out = append(out, capital(line)+".")
	}
	return strings.Join(out, " ") + " It takes the change as soon as a kakel reaches it."
}

// phoneRemove asks, and then takes the phone id off the network, and its
// key out of the secrets.
func (a *app) phoneRemove(id string) {
	name := a.phoneNameOf(id)
	what := "Couldn't remove " + name
	p, ok := a.phoneActs(what, id)
	if !ok {
		return
	}
	m := a.net.m
	q := Ask{Title: "Remove " + name + " from " + netName(a.net.info) + "?",
		Text: "Its key stops working on " + a.phoneEveryRelay() + " at once, and its WireGuard tunnels go dead. Anything it already opened, it may have kept.\n\n" +
			"Its tunnels stay in the WireGuard app but reach nothing. Delete them there. To use the phone again, add it again: it gets a new key.",
		Facts: []AskFact{{Label: "Phone key", Name: phoneKeyShort(name, p.WireGuard)}},
		Yes:   "Remove", No: "Cancel", Danger: true}
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.events <- func() {
			if err != nil || !ans.Yes || a.net.m != m {
				return
			}
			if _, ok := a.phoneActs(what, id); !ok {
				return
			}
			a.withSecrets(what, func(v *secrets.Vault) error {
				if _, ok := a.phoneActs(what, id); !ok || a.net.m != m {
					return nil
				}
				admin, err := a.netAdminKey(v)
				if err != nil {
					return err
				}
				a.phoneTakeOff(m, admin, id, name)
				return nil
			})
		}
	}()
}

// phoneTakeOff takes the phone id, called name, off the network.
func (a *app) phoneTakeOff(m *netmember.Member, admin ed25519.PrivateKey, id, name string) {
	a.net.busy = "Removing " + name + "…"
	a.showNetwork()
	gone := func() bool {
		r, err := m.Roster()
		if err != nil {
			return false
		}
		_, in := r.Phone(id)
		return !in
	}
	var off, unsure bool
	var behind error
	a.netStep(func(ctx context.Context) error {
		err := phoneTakeAway(m, ctx, admin, id)
		if off = gone(); !off && netmember.MayStand(err) {
			// The answer may be what was lost: asked again, the relays say.
			asked := m.PhoneGone(ctx, id)
			off = gone()
			unsure = !off && !errors.Is(asked, netmember.ErrPhoneKnown)
			if off {
				// Its record goes now. It signs nothing more.
				err = phoneTakeAway(m, ctx, admin, id)
			}
		}
		if off {
			behind = m.EveryRelayHolds(ctx)
		}
		return err
	}, func(err error) {
		a.net.busy = ""
		a.phoneRosterNow(m)
		if unsure {
			a.failed("Not known yet whether "+name+" was removed", capital(err.Error())+". If it is still under Phones once every relay answers, remove it again.")
			return
		}
		if !off {
			a.failed("Couldn't remove "+name, capital(err.Error())+". Nothing was changed.")
			return
		}
		log.Printf("network: removed the phone %s from %s", name, netName(a.net.info))
		a.phoneSend(m)
		if err != nil {
			a.failed("Removed "+name+", with trouble", capital(err.Error())+".")
		}
		if behind != nil {
			// The clean-up takes its key out once no relay has the phone.
			a.failed(name+"'s key still works on a relay", phoneBehindWords(behind)+" Until it does, "+name+" can connect there, but your kakels refuse it once they know it was removed.")
			return
		}
		a.phoneItemsOff(name, a.phoneOldItems(id, ""))
		a.phoneSettle(m, id)
		if err == nil {
			a.worked("Removed "+name, "Its key works on no relay now. Delete its tunnels in the WireGuard app.", "")
		}
	})
}

// relayKeyChanged asks, and then puts the WireGuard key of the relay at
// addr in the network, in place of the one the network has.
func (a *app) relayKeyChanged(addr string) {
	m, r := a.net.m, a.net.roster
	name := a.phoneRelayName(addr)
	what := "Couldn't change " + name + "'s WireGuard key"
	if m == nil || r == nil || a.net.busy != "" || a.net.adding != nil {
		return
	}
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == addr })
	if i < 0 {
		return
	}
	rl := r.Relays[i]
	text := "It runs WireGuard with another key than the network has for it, so no phone gets in by it. That is so after its folder was lost or replaced. " +
		"If you didn't change anything on it, find out why first: whoever holds the new key reads what phones send through it.\n\n"
	if phones := a.phonesRescan(); phones != "" {
		text += "With the new key in the network, each phone needs its " + name + " code again: " + phones + ". Their other tunnels work on."
	} else {
		text += "With the new key in the network, phones you add can use it."
	}
	go func() {
		ans, err := a.ask(a.ctx, Ask{Title: "Use " + name + "'s new WireGuard key?", Text: text, Yes: "Use the new key", Icon: "key-round"})
		a.events <- func() {
			if err != nil || !ans.Yes || a.net.m != m || a.net.busy != "" || a.net.adding != nil {
				return
			}
			var behind error
			a.netWithAdmin(what, "Putting "+name+"'s new WireGuard key in the network…",
				func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
					// Asked now: it may have started with another since.
					c := m.ClientOf(rl)
					info, err := c.WireGuard(ctx)
					c.Close()
					if err != nil {
						return err
					}
					if err := m.ChangeRelayWireGuard(ctx, admin, addr, info.Key, info.Port); err != nil {
						return err
					}
					behind = m.EveryRelayHolds(ctx)
					return nil
				}, func(err error) {
					if err != nil {
						a.failed(what, capital(err.Error())+".")
						return
					}
					log.Printf("network: the relay at %s has a new WireGuard key in the network", addr)
					if behind != nil {
						a.failed("Not every relay has "+name+"'s new key yet", phoneBehindWords(behind))
					}
					a.phoneSend(m)
					says := "Phones can use " + name + " again."
					if phones := a.phonesRescan(); phones != "" {
						says = "Each phone needs its " + name + " code again: " + phones + ". Choose Show the codes again… from its menu under Phones."
					}
					a.worked(capital(name)+"'s new WireGuard key is in the network", says, "")
				})
			a.showNetwork()
		}
	}()
}

// phonesRescan are the network's phones, each with the kakel that shows
// its codes, "" for none.
func (a *app) phonesRescan() string {
	var out []string
	for _, p := range a.phonesState() {
		switch {
		case p.Lost:
			out = append(out, p.Name+" (codes lost: give it a new key)")
		case p.Here:
			out = append(out, p.Name+" (codes on this kakel)")
		case p.KeptBy != "":
			out = append(out, p.Name+" (codes on "+p.KeptBy+")")
		default:
			out = append(out, p.Name)
		}
	}
	return wordsAnd(out)
}

// phonesKept are the names of the phones whose key the kakel device
// keeps, by phone ID, in the roster's order.
func (a *app) phonesKept(device string) (ids, names []string) {
	for _, p := range a.net.roster.Phones {
		if b, known := a.net.phoneNames[p.ID]; known && b.KeptBy == device {
			ids, names = append(ids, p.ID), append(names, a.phoneNameOf(p.ID))
		}
	}
	return ids, names
}
