package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/settings"
)

// Phone addresses (review/phones-plan.md): which ports of the user's
// kakels phones reach, at which address in the tunnel, through which
// relays. The map is in the roster, so each change is one version of it,
// signed with the admin key from the secrets. One change is made at a
// time, on top of the map the user saw: when another kakel changed it
// meanwhile, nothing is saved, and the page says so and shows the newest.

// The intents of Phone addresses. A Key is a NetPhoneAddr's, and a Relay
// the address of one of the network's relays.
type (
	// NetworkAddrNone says Add an address… was clicked while no relay
	// can carry one.
	NetworkAddrNone struct{}
	// NetworkAddrAdd gives the port Port of the kakel Kakel the address
	// Addr, as 10.98.99.2:3773, with the name Name, "" for none, carried
	// by the relays Via.
	NetworkAddrAdd struct {
		Kakel, Port, Addr, Name string
		Via                     []string
	}
	// NetworkAddrVia says whether a relay carries an address.
	NetworkAddrVia struct {
		Key, Relay string
		On         bool
	}
	// NetworkAddrName asks for an address's name.
	NetworkAddrName struct{ Key string }
	// NetworkAddrDelete takes an address away.
	NetworkAddrDelete struct{ Key string }
	// NetworkAddrCopy copies the link to an address, or the ssh command.
	NetworkAddrCopy struct{ Key string }
	// NetworkAddrNames turns names for phones on or off.
	NetworkAddrNames struct{ On bool }
	// NetworkAddrDefault says whether a relay carries new addresses,
	// unless others are ticked for one.
	NetworkAddrDefault struct {
		Relay string
		On    bool
	}
)

// The forms NetworkState.Form names for Phone addresses: an address's own
// is NetPhoneAddr.Form.
const (
	// NetFormAddrs is the section's, for what no address shows.
	NetFormAddrs = "phoneaddrs"
	// NetFormAddrAdd is Add an address.
	NetFormAddrAdd = "phoneaddr-add"
	// NetFormAddrNames is the switch for names.
	NetFormAddrNames = "phoneaddr-names"
	// NetFormAddrDefault is the relays of new addresses.
	NetFormAddrDefault = "phoneaddr-default"
	// netFormAddr comes before an address's Key.
	netFormAddr = "phoneaddr:"
)

// NetPhoneMap is Phone addresses as Settings › Network shows it.
type NetPhoneMap struct {
	Rows []NetPhoneAddr
	// Kakels are the kakels with a port that can have an address, this
	// one first.
	Kakels []NetPhoneKakel
	// Carriers are the relays, ticked as they carry a new address, and
	// Default says which those are, in words.
	Carriers []NetPhoneCarrier
	Default  string
	// None says why no address can be added now, as no relay could carry
	// one, "" when one can.
	None string
	// Names says phones can look names up, and NamesNote what that
	// means for the phones there are, "" for nothing.
	Names     bool
	NamesNote string
	// Wait says why nothing here can be changed now, as a change is on
	// its way, and Busy is what it is in words; BusyForm is the form it
	// was made on.
	Wait, Busy, BusyForm string
	// Added counts the addresses added here, so the form closes and
	// empties as one is.
	Added uint64
}

// NetPhoneAddr is one address phones open.
type NetPhoneAddr struct {
	// Key tells it from the others: it stays as its relays and its name
	// change.
	Key string
	// Addr is the address and port, and Name the name phones look up.
	Addr, Name string
	// Port is the port it leads to, KakelName the kakel offering it, and
	// Goes where the port answers there, "" when not known.
	Port, KakelName, Goes string
	// SSH says it is SSH: phones open it with an SSH app, not a browser.
	SSH bool
	// Says is what keeps phones from opening it now, "" for nothing. Gone
	// says it can't come back as it stands: Delete is all there is to do.
	Says string
	Gone bool
	// Relays are the network's relays, ticked as they carry it.
	Relays []NetPhoneCarrier
}

// Form is the address's own form, for what goes wrong with it.
func (p NetPhoneAddr) Form() string { return netFormAddr + p.Key }

// NetPhoneCarrier is a relay that may carry an address.
type NetPhoneCarrier struct {
	// Relay is its address, and Name what it is called.
	Relay, Name string
	On          bool
	// Why says why it can't be ticked, "" when it can.
	Why string
	// Warn is what to read before it is ticked, "" for the user's own
	// relay.
	Warn string
}

// NetPhoneKakel is a kakel offering ports.
type NetPhoneKakel struct {
	ID, Name string
	Ports    []NetPhonePort
}

// NetPhonePort is a port that can have an address: what it is called,
// where it answers, the address and name it gets unless the user types
// others, and Note, why the address has another port, "" when it has not.
type NetPhonePort struct {
	Name, Where, Addr, DNS, Note string
	SSH                          bool
}

// phoneMapHere is the program's hold on the phone addresses.
type phoneMapHere struct {
	// via are the relays, by WireGuard key, that carry new addresses, as
	// the phone settings record says, and kept that there is one.
	via  [][]byte
	kept bool
	// change is the change on its way, nil for none.
	change *phoneMapChange
	added  uint64
}

// phoneMapChange is a change from its click until it is made, or given
// up as the secrets stay locked. It shows as if made where a switch or a
// chip was clicked.
type phoneMapChange struct {
	form, busy string
	// addrs is the map it makes, names the switch for names and via the
	// relays of new addresses, each nil when the change is not of it.
	addrs []network.PhoneAddr
	names *bool
	via   [][]byte
}

// errPhoneMapNotAdmin says this kakel only reads the phone addresses.
var errPhoneMapNotAdmin = errors.New("only a laptop or desktop holding the network's admin key changes the phone addresses")

// handleNetworkAddrs carries out an intent about the phone addresses, and
// reports whether it was one.
func (a *app) handleNetworkAddrs(in any) bool {
	switch in := in.(type) {
	case NetworkAddrNone:
		if why := a.phoneNoCarrier(); why != nil {
			a.phoneMapProblem(NetFormAddrs, why)
		}
	case NetworkAddrAdd:
		a.phoneAddrAdd(in)
	case NetworkAddrVia:
		a.phoneAddrVia(in)
	case NetworkAddrName:
		a.phoneAddrName(in.Key)
	case NetworkAddrDelete:
		a.phoneAddrDelete(in.Key)
	case NetworkAddrCopy:
		a.phoneAddrCopy(in.Key)
	case NetworkAddrNames:
		a.phoneAddrNames(in.On)
	case NetworkAddrDefault:
		a.phoneAddrDefault(in)
	case NetworkOfferSSH:
		a.offerSSH()
	default:
		return false
	}
	return true
}

// phoneRecords reads the phones' records and the phone settings from m's
// copy.
func (a *app) phoneRecords(m *netmember.Member) {
	a.net.phoneNames = m.Phones()
	set, ok := m.PhoneSettings()
	a.net.phoneMap.via, a.net.phoneMap.kept = set.Via, ok
}

// phoneMapForget drops what went wrong with a phone address, as the page
// that says it closes.
func (a *app) phoneMapForget() {
	if strings.HasPrefix(a.net.form, "phoneaddr") || a.net.form == NetFormOfferSSH {
		a.net.problem, a.net.form = "", ""
		a.showNetwork()
	}
}

// phoneMapProblem says what went wrong with the phone addresses on form,
// or in a toast when Settings closed meanwhile. Either way it is in the
// Window Log.
func (a *app) phoneMapProblem(form string, err error) {
	if !slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.Kind == KindSettings }) {
		a.failed("Couldn't change the phone addresses", capital(err.Error())+".")
		return
	}
	if key, ok := strings.CutPrefix(form, netFormAddr); ok && a.phoneAddrAt(key) < 0 {
		// The address it was about is gone.
		form = NetFormAddrs
	}
	a.netProblemOnly(form, err)
}

// phoneMapWait says why the phone addresses can't be changed now, "" when
// they can.
func (a *app) phoneMapWait() string {
	if c := a.net.phoneMap.change; c != nil {
		return c.busy
	}
	return a.net.busy
}

// phoneAddrKeys are the Keys of the entries of addrs, in their order.
func phoneAddrKeys(addrs []network.PhoneAddr) []string {
	seen := map[string]int{}
	out := make([]string, len(addrs))
	for i, pa := range addrs {
		k := pa.Addr.String() + "|" + pa.Device + "|" + pa.Port
		seen[k]++
		if n := seen[k]; n > 1 {
			k += "#" + strconv.Itoa(n)
		}
		out[i] = k
	}
	return out
}

// phoneAddrAt is where in the roster's map the entry with key is, -1 for
// nowhere.
func (a *app) phoneAddrAt(key string) int {
	if a.net.roster == nil {
		return -1
	}
	return slices.Index(phoneAddrKeys(a.net.roster.PhoneAddrs), key)
}

// phoneRelayKey is the WireGuard key phones know the relay rl by: the
// roster's, or the one the relay gives and waits with, nil for none.
func (a *app) phoneRelayKey(rl network.Relay) []byte {
	if rl.WireGuard.LiveWG() {
		return rl.WireGuard.Key
	}
	if h := a.net.relays[rl.Address]; h != nil && len(h.wireGuard.Key) > 0 && (rl.WireGuard == nil || len(rl.WireGuard.Key) == 0 || bytes.Equal(rl.WireGuard.Key, h.wireGuard.Key)) {
		return h.wireGuard.Key
	}
	return nil
}

// phoneDefaults says, for each relay of the roster, whether it carries
// new addresses: those the settings record names, or the first relay
// while there is none.
func (a *app) phoneDefaults() []bool {
	pm, r := &a.net.phoneMap, a.net.roster
	out := make([]bool, len(r.Relays))
	via, kept := pm.via, pm.kept
	if c := pm.change; c != nil && c.via != nil {
		via, kept = c.via, true
	}
	for i, rl := range r.Relays {
		if !kept {
			out[i] = i == 0
			continue
		}
		key := a.phoneRelayKey(rl)
		out[i] = key != nil && slices.ContainsFunc(via, func(k []byte) bool { return bytes.Equal(k, key) })
	}
	return out
}

// phoneRelayNoKey says why the relay rl, called name, can't carry what,
// nil when it can.
func (a *app) phoneRelayNoKey(rl network.Relay, name, what string) error {
	h := a.net.relays[rl.Address]
	switch {
	case a.phoneRelayKey(rl) != nil:
		return nil
	case h != nil && h.noWireGuard:
		return netmember.NoWireGuard(name, what)
	case h == nil || !h.reached:
		return fmt.Errorf("%s can't be reached now, so kakel can't ask whether it runs WireGuard. Try again once it answers", name)
	}
	return fmt.Errorf("%s hasn't said whether it runs WireGuard yet. Try again in a moment", name)
}

// phoneNoCarrier says why no address can be added, as no relay could
// carry it, nil when one could.
func (a *app) phoneNoCarrier() error {
	r := a.net.roster
	if r == nil || len(r.Relays) == 0 {
		return errors.New("the network has no relay to carry an address")
	}
	for _, rl := range r.Relays {
		if a.phoneRelayKey(rl) != nil {
			return nil
		}
	}
	first := 0
	for i, on := range a.phoneDefaults() {
		if on {
			first = i
			break
		}
	}
	return a.phoneRelayNoKey(r.Relays[first], r.RelayNames()[first], "the address")
}

// phoneMapChanges makes the change c: with the admin key from the
// secrets, unlocked if need be, do runs as one step, and done follows
// when it went through. Only one is on its way at a time.
func (a *app) phoneMapChanges(c *phoneMapChange, do func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error, done func()) {
	pm, m := &a.net.phoneMap, a.net.m
	if m == nil || !m.Joined() || a.net.roster == nil || a.phoneMapWait() != "" {
		return
	}
	if a.net.info.AdminItem == "" {
		a.phoneMapProblem(c.form, errPhoneMapNotAdmin)
		return
	}
	a.netProblemOnly(a.net.form, nil)
	pm.change = c
	over := func() {
		if a.net.m == m && a.net.phoneMap.change == c {
			a.net.phoneMap.change = nil
		}
		a.showNetwork()
	}
	a.withSecretsOr("Couldn't change the phone addresses", func(v *secrets.Vault) error {
		if a.net.m != m || a.net.phoneMap.change != c {
			return nil
		}
		if a.net.busy != "" {
			over()
			a.phoneMapProblem(c.form, errors.New("kakel was busy with something else as your secrets opened: try again"))
			return nil
		}
		admin, err := a.netAdminKey(v)
		if err != nil {
			over()
			return err
		}
		a.net.busy = c.busy
		a.netStep(func(ctx context.Context) error { return do(ctx, m, admin) }, func(err error) {
			a.net.busy = ""
			if a.net.m != m {
				return
			}
			if r, rerr := m.Roster(); rerr == nil {
				a.netKnows(r, m.Names())
			}
			over()
			if err != nil {
				a.phoneMapProblem(c.form, err)
			} else {
				done()
			}
			go a.netRefresh(a.net.ctx, m, nil, 0)
		})
		a.showNetwork()
		return nil
	}, over)
}

// phoneMapSet makes addrs the network's phone addresses. Each relay among
// need runs WireGuard and isn't in the network with it yet: its key goes
// in first, in a version of its own.
func (a *app) phoneMapSet(c *phoneMapChange, addrs []network.PhoneAddr, need []network.Relay, done func()) {
	r := a.net.roster
	base := slices.Clone(r.PhoneAddrs)
	type adds struct {
		rl   network.Relay
		name string
		key  []byte
	}
	var first []adds
	for _, rl := range need {
		if !rl.WireGuard.LiveWG() {
			first = append(first, adds{rl, a.phoneRelayName(rl.Address), a.phoneRelayKey(rl)})
		}
	}
	// The relays that carry new addresses are written down with the first
	// address, so they stay the same when the relays change order.
	var keep [][]byte
	if pm := &a.net.phoneMap; !pm.kept && len(addrs) > len(base) && len(r.Relays) > 0 {
		if key := a.phoneRelayKey(r.Relays[0]); key != nil {
			keep = [][]byte{key}
		}
	}
	a.phoneMapChanges(c, func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
		for _, f := range first {
			info, err := phoneRelayInfo(ctx, m, f.rl)
			if err != nil {
				return fmt.Errorf("%s runs WireGuard, but didn't give its key for the network: %w", f.name, err)
			}
			if !bytes.Equal(info.Key, f.key) {
				return fmt.Errorf("%s has another WireGuard key than a moment ago: try again", f.name)
			}
			wg := network.RelayWG{Key: info.Key, Port: info.Port}
			if f.rl.WireGuard != nil {
				wg.Host = f.rl.WireGuard.Host
			}
			if err := m.SetRelayWireGuard(ctx, admin, f.rl.Address, wg); err != nil {
				return fmt.Errorf("couldn't put %s's WireGuard key in the network: %w", f.name, err)
			}
			log.Printf("network: the WireGuard key of the relay at %s is in the network, on UDP port %d", f.rl.Address, info.Port)
		}
		if err := m.SetPhoneAddrs(ctx, admin, base, addrs); err != nil {
			return err
		}
		if keep != nil {
			if err := m.SetPhoneSettings(netmember.PhoneSettingsBody{Via: keep}); err != nil {
				log.Printf("network: keep which relays carry new phone addresses: %v", err)
			}
		}
		return nil
	}, done)
}

// phoneRelayInfo asks the relay rl for its WireGuard key and port.
func phoneRelayInfo(ctx context.Context, m *netmember.Member, rl network.Relay) (relay.WireGuardInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, phoneAskWithin)
	defer cancel()
	c := m.ClientOf(rl)
	defer c.Close()
	return c.WireGuard(ctx)
}

// phoneAddrAdd adds an address, once what was typed checks.
func (a *app) phoneAddrAdd(in NetworkAddrAdd) {
	r := a.net.roster
	if r == nil || a.phoneMapWait() != "" {
		return
	}
	pa, need, err := a.phoneAddrNew(in)
	if err != nil {
		a.phoneMapProblem(NetFormAddrAdd, err)
		return
	}
	on := a.netPortKakelName(in.Kakel)
	a.phoneMapSet(&phoneMapChange{form: NetFormAddrAdd, busy: "Adding " + in.Port + " on " + on + "…"},
		append(slices.Clone(r.PhoneAddrs), pa), need, func() {
			a.net.phoneMap.added++
			log.Printf("network: phones reach %s on %s at %s", pa.Port, on, pa.Addr)
		})
}

// phoneAddrNew is the map entry in asks for, and the relays carrying it,
// or what is wrong with it.
func (a *app) phoneAddrNew(in NetworkAddrAdd) (network.PhoneAddr, []network.Relay, error) {
	r := a.net.roster
	none := func(err error) (network.PhoneAddr, []network.Relay, error) { return network.PhoneAddr{}, nil, err }
	if in.Port == "" {
		return none(errors.New("pick a kakel and one of its ports first"))
	}
	if _, ok := r.Device(in.Kakel); !ok {
		return none(errors.New("that kakel is no longer in the network: pick another"))
	}
	at, err := netip.ParseAddrPort(strings.TrimSpace(in.Addr))
	if err != nil {
		return none(fmt.Errorf("give %s an address and port, as 10.98.99.2:3773", in.Port))
	}
	pa := network.PhoneAddr{Addr: at, Device: in.Kakel, Port: in.Port, Name: strings.ToLower(strings.TrimSpace(in.Name)), Via: [][]byte{}}
	if err := a.phoneAddrCheck(pa, -1); err != nil {
		return none(err)
	}
	var need []network.Relay
	names := r.RelayNames()
	for i, rl := range r.Relays {
		if !slices.Contains(in.Via, rl.Address) {
			continue
		}
		if err := a.phoneRelayNoKey(rl, names[i], in.Port); err != nil {
			return none(err)
		}
		pa.Via, need = append(pa.Via, slices.Clone(a.phoneRelayKey(rl))), append(need, rl)
	}
	if len(need) > 0 {
		return pa, need, nil
	}
	// None ticked: when the relay that carries new addresses can't, that
	// is why.
	for i, on := range a.phoneDefaults() {
		if on {
			if err := a.phoneRelayNoKey(r.Relays[i], names[i], in.Port); err != nil {
				return none(err)
			}
		}
	}
	return none(fmt.Errorf("tick a relay to carry %s: no relay carries it now", in.Port))
}

// phoneAddrCheck says what is wrong with pa in the map, at i, or new with
// -1: what any reader would refuse, and an address or a name another
// entry has.
func (a *app) phoneAddrCheck(pa network.PhoneAddr, i int) error {
	if err := netmember.CheckPhoneAddr(pa); err != nil {
		return err
	}
	for j, o := range a.net.roster.PhoneAddrs {
		if j == i {
			continue
		}
		has := o.Port + " on " + a.phoneAddrKakel(o)
		if o.Addr.IsValid() && o.Addr.Addr().Unmap().WithZone("") == pa.Addr.Addr() && o.Addr.Port() == pa.Addr.Port() {
			return fmt.Errorf("%s is taken: %s has it. Give %s another address or port", pa.Addr, has, pa.Port)
		}
		if pa.Name != "" && o.Name == pa.Name {
			return fmt.Errorf("the name %s is taken: %s has it. Give %s another", pa.Name, has, pa.Port)
		}
	}
	return nil
}

// phoneAddrKakel is what the kakel of the map entry pa is called.
func (a *app) phoneAddrKakel(pa network.PhoneAddr) string {
	if d, ok := a.net.roster.Device(pa.Device); ok {
		return a.netKakelName(d)
	}
	if n := a.net.names[pa.Device]; n != "" {
		return n
	}
	return "a kakel no longer here"
}

// phoneAddrVia has a relay carry an address, or no longer.
func (a *app) phoneAddrVia(in NetworkAddrVia) {
	i, r := a.phoneAddrAt(in.Key), a.net.roster
	if i < 0 || a.phoneMapWait() != "" {
		return
	}
	j := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == in.Relay })
	if j < 0 {
		return
	}
	rl, name := r.Relays[j], r.RelayNames()[j]
	was := r.PhoneAddrs[i]
	form := netFormAddr + in.Key
	if err := a.phoneRelayNoKey(rl, name, was.Port); err != nil && in.On {
		a.phoneMapProblem(form, err)
		return
	}
	key := a.phoneRelayKey(rl)
	if was.Carries(key) == in.On {
		return
	}
	pa := was
	pa.Via = [][]byte{}
	carried := false
	for _, k := range was.Via {
		if !bytes.Equal(k, key) {
			pa.Via = append(pa.Via, k)
			carried = carried || slices.ContainsFunc(r.WireGuardRelays(), func(o network.Relay) bool { return bytes.Equal(o.WireGuard.Key, k) })
		}
	}
	busy := capital(name) + " stops carrying " + was.Port + "…"
	says := "no longer carries"
	var need []network.Relay
	if in.On {
		pa.Via, need = append(pa.Via, slices.Clone(key)), []network.Relay{rl}
		busy, says = capital(name)+" starts carrying "+was.Port+"…", "carries"
	} else if !carried {
		a.phoneMapProblem(form, fmt.Errorf("%s is the one relay that carries %s: tick another first, or delete the address", name, was.Port))
		return
	}
	addrs := slices.Clone(r.PhoneAddrs)
	addrs[i] = pa
	a.phoneMapSet(&phoneMapChange{form: form, busy: busy, addrs: addrs}, addrs, need, func() {
		log.Printf("network: %s %s %s at %s now", name, says, pa.Port, pa.Addr)
	})
}

// phoneAddrDelete takes an address away.
func (a *app) phoneAddrDelete(key string) {
	i, r := a.phoneAddrAt(key), a.net.roster
	if i < 0 || a.phoneMapWait() != "" {
		return
	}
	pa := r.PhoneAddrs[i]
	addrs := slices.Delete(slices.Clone(r.PhoneAddrs), i, i+1)
	a.phoneMapSet(&phoneMapChange{form: netFormAddr + key, busy: "Deleting " + pa.Addr.String() + "…"}, addrs, nil, func() {
		log.Printf("network: phones no longer reach %s at %s", pa.Port, pa.Addr)
	})
}

// phoneAddrName asks for an address's name, and gives it.
func (a *app) phoneAddrName(key string) {
	i := a.phoneAddrAt(key)
	if i < 0 || a.phoneMapWait() != "" {
		return
	}
	pa := a.net.roster.PhoneAddrs[i]
	name := pa.Name
	if name == "" {
		name = netmember.PhoneNameFor(pa.Port, a.phoneAddrKakel(pa), a.net.roster.PhoneAddrs)
	}
	q := Ask{Title: "What do phones call " + pa.Port + " on " + a.phoneAddrKakel(pa) + "?", Icon: "smartphone",
		Text:    "A phone opens it by this name, or at " + pa.Addr.String() + ". The name ends in .kakel. Leave it empty for no name.",
		Prompts: []string{"Name, as t3.desktop.kakel"}, Values: []string{name}, Yes: "Save"}
	if !a.net.roster.PhoneNames {
		q.Text += " Names are off now: phones look this up once they are on."
	}
	go a.phoneAddrAskName(key, q)
}

// phoneAddrAskName asks q for the name of the address with key, again
// with what is wrong until it checks, and gives it. It runs on a
// goroutine of its own.
func (a *app) phoneAddrAskName(key string, q Ask) {
	ans, err := a.ask(a.ctx, q)
	if err != nil || !ans.Yes || len(ans.Answers) == 0 {
		return
	}
	a.events <- func() {
		i, r := a.phoneAddrAt(key), a.net.roster
		if i < 0 {
			a.phoneMapProblem(NetFormAddrs, errors.New("the address was deleted on another kakel before its name was saved"))
			a.showNetwork()
			return
		}
		if why := a.phoneMapWait(); why != "" {
			a.phoneMapProblem(netFormAddr+key, errors.New("another change was on its way, so the name wasn't saved: try again"))
			a.showNetwork()
			return
		}
		pa := r.PhoneAddrs[i]
		was := pa.Name
		pa.Name = strings.ToLower(strings.TrimSpace(ans.Answers[0]))
		if pa.Name == was {
			return
		}
		if err := a.phoneAddrCheck(pa, i); err != nil {
			q.Problem, q.Values = capital(err.Error())+".", []string{ans.Answers[0]}
			go a.phoneAddrAskName(key, q)
			return
		}
		addrs := slices.Clone(r.PhoneAddrs)
		addrs[i] = pa
		a.phoneMapSet(&phoneMapChange{form: netFormAddr + key, busy: "Saving the name…"}, addrs, nil, func() {
			log.Printf("network: phones call %s %q", pa.Addr, pa.Name)
		})
		a.showNetwork()
	}
}

// phoneAddrCopy copies what opens an address: its link, or for SSH the
// command. It is the address, not the name, which always works.
func (a *app) phoneAddrCopy(key string) {
	i := a.phoneAddrAt(key)
	if i < 0 {
		return
	}
	pa := a.net.roster.PhoneAddrs[i]
	if pa.SSH() {
		cmd := "ssh user@" + pa.Addr.Addr().String()
		if p := pa.Addr.Port(); p != 22 {
			cmd += " -p " + strconv.Itoa(int(p))
		}
		a.post(Notice{Title: "Command copied", Body: "Write your user name in place of user: " + cmd, Kind: NoticeWorked, Clipboard: cmd})
		return
	}
	link := "http://" + pa.Addr.String()
	if pa.Addr.Port() == 80 {
		link = "http://" + pa.Addr.Addr().String()
	}
	a.post(Notice{Title: "Link copied", Body: link + " opens on a phone while its tunnel is on.", Kind: NoticeWorked, Clipboard: link})
}

// phoneAddrNames turns names for phones on or off.
func (a *app) phoneAddrNames(on bool) {
	if a.net.roster == nil || a.net.roster.PhoneNames == on {
		return
	}
	c := &phoneMapChange{form: NetFormAddrNames, busy: "Turning names on…", names: &on}
	says := "on"
	if !on {
		c.busy, says = "Turning names off…", "off"
	}
	a.phoneMapChanges(c, func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
		return m.SetPhoneNames(ctx, admin, on)
	}, func() { log.Printf("network: names for phones are %s", says) })
}

// phoneAddrDefault has a relay carry new addresses, or no longer. It is a
// record, so it takes no admin key.
func (a *app) phoneAddrDefault(in NetworkAddrDefault) {
	m, r, pm := a.net.m, a.net.roster, &a.net.phoneMap
	if m == nil || r == nil || a.phoneMapWait() != "" {
		return
	}
	if a.net.info.AdminItem == "" {
		a.phoneMapProblem(NetFormAddrDefault, errPhoneMapNotAdmin)
		return
	}
	names, now := r.RelayNames(), a.phoneDefaults()
	via := [][]byte{}
	for i, rl := range r.Relays {
		if rl.Address == in.Relay {
			if err := a.phoneRelayNoKey(rl, names[i], "a new address"); err != nil && in.On {
				a.phoneMapProblem(NetFormAddrDefault, err)
				return
			}
			if now[i] == in.On {
				return
			}
			now[i] = in.On
		}
		if key := a.phoneRelayKey(rl); now[i] && key != nil {
			via = append(via, slices.Clone(key))
		}
	}
	if len(via) == 0 {
		a.phoneMapProblem(NetFormAddrDefault, errors.New("a relay must carry new addresses: tick another first"))
		return
	}
	c := &phoneMapChange{form: NetFormAddrDefault, busy: "Saving which relays carry new addresses…", via: via}
	a.netProblemOnly(a.net.form, nil)
	pm.change = c
	a.netStep(func(context.Context) error { return m.SetPhoneSettings(netmember.PhoneSettingsBody{Via: via}) }, func(err error) {
		if a.net.m != m || a.net.phoneMap.change != c {
			return
		}
		a.net.phoneMap.change = nil
		a.phoneRecords(m)
		if err != nil {
			a.phoneMapProblem(NetFormAddrDefault, err)
			return
		}
		log.Printf("network: %s", a.phoneDefaultWords())
		go a.netRefresh(a.net.ctx, m, nil, 0)
	})
}

// phoneDefaultWords says which relays carry new addresses.
func (a *app) phoneDefaultWords() string {
	r := a.net.roster
	var on []string
	names := r.RelayNames()
	for i, is := range a.phoneDefaults() {
		if is {
			on = append(on, names[i])
		}
	}
	if len(on) == 0 {
		return "The relay that carried new addresses is no longer in the network. Pick another."
	}
	return "New addresses are carried by " + wordsAnd(on) + "."
}

// wordsAnd is ws in a sentence: "a", "a and b", "a, b and c".
func wordsAnd(ws []string) string {
	if len(ws) < 2 {
		return strings.Join(ws, "")
	}
	return strings.Join(ws[:len(ws)-1], ", ") + " and " + ws[len(ws)-1]
}

// PhoneCarrierWarn is what to read before the relay called name carries
// port, or a new address for "".
func PhoneCarrierWarn(name, port string, ssh bool) string {
	big := capital(name)
	switch {
	case ssh:
		return big + " can't read this: SSH is encrypted all the way to the kakel. If someone controls " + name +
			" they can reach its sign-in as your phone, but not past it. Fine for SSH."
	case port == "":
		return big + " can read what phones open at new addresses, and if someone controls " + name +
			" they can open them as your phone. Fine for SSH; think twice for anything else."
	}
	return big + " can read this, and if someone controls " + name + " they can open it as your phone. Fine for SSH; think twice for " + port + "."
}

// phoneCarriers are the relays as one address, or a new one, has them: on
// says which carry it.
func (a *app) phoneCarriers(port string, ssh bool, on func(i int, rl network.Relay) bool) []NetPhoneCarrier {
	r := a.net.roster
	names, defaults := r.RelayNames(), a.phoneDefaults()
	what := port
	if what == "" {
		what = "a new address"
	}
	var out []NetPhoneCarrier
	for i, rl := range r.Relays {
		c := NetPhoneCarrier{Relay: rl.Address, Name: names[i], On: on(i, rl)}
		if err := a.phoneRelayNoKey(rl, names[i], what); err != nil {
			c.Why = capital(err.Error()) + "."
		}
		// The first relay is the user's own box, while it carries what is
		// new: any other may be a server they rent.
		if i > 0 || !defaults[i] {
			c.Warn = PhoneCarrierWarn(names[i], port, ssh)
		}
		out = append(out, c)
	}
	return out
}

// phoneMapState is Phone addresses as Settings › Network shows it.
func (a *app) phoneMapState() NetPhoneMap {
	r, pm := a.net.roster, &a.net.phoneMap
	if r == nil {
		return NetPhoneMap{}
	}
	out := NetPhoneMap{Names: r.PhoneNames, Wait: a.phoneMapWait(), Added: pm.added, Default: a.phoneDefaultWords()}
	if c := pm.change; c != nil {
		out.Busy, out.BusyForm = c.busy, c.form
		if c.names != nil {
			out.Names = *c.names
		}
	}
	if err := a.phoneNoCarrier(); err != nil {
		out.None = capital(err.Error()) + "."
	}
	defaults := a.phoneDefaults()
	out.Carriers = a.phoneCarriers("", false, func(i int, _ network.Relay) bool { return defaults[i] })
	out.Rows = a.phoneAddrRows()
	out.Kakels = a.phoneMapKakels()
	named := slices.ContainsFunc(r.PhoneAddrs, func(pa network.PhoneAddr) bool { return pa.Name != "" })
	switch {
	case len(r.Phones) == 0:
	case out.Names:
		out.NamesNote = "A phone added while names were off must have its codes scanned again before it knows the names. Its codes come from the list of phones above."
	case named:
		out.NamesNote = "A phone whose codes were scanned while names were on can look nothing up while its tunnel is on now. Scan its codes again: they come from the list of phones above."
	}
	return out
}

// phoneAddrRows are the addresses, in the roster's order.
func (a *app) phoneAddrRows() []NetPhoneAddr {
	r := a.net.roster
	shown := r.PhoneAddrs
	if c := a.net.phoneMap.change; c != nil && len(c.addrs) == len(shown) {
		shown = c.addrs
	}
	var out []NetPhoneAddr
	keys := phoneAddrKeys(r.PhoneAddrs)
	live := r.LivePhoneAddrs()
	for i, pa := range shown {
		row := NetPhoneAddr{Key: keys[i], Addr: pa.Addr.String(), Name: pa.Name, Port: pa.Port, KakelName: a.phoneAddrKakel(pa), SSH: pa.SSH()}
		if !pa.Addr.IsValid() {
			row.Addr = "No address"
		}
		d, in := r.Device(pa.Device)
		l := slices.IndexFunc(live, func(o network.PhoneAddr) bool { return o.Addr == pa.Addr })
		switch {
		case !in:
			row.Gone = true
			row.Says = "The kakel this led to is no longer in your network, so phones can't open it."
		case l < 0:
			row.Gone = true
			row.Says = "Your kakels and relays skip this address, so phones can't open it."
			if err := netmember.CheckPhoneAddr(pa); err != nil {
				row.Says = capital(err.Error()) + ". Until then phones can't open this: delete it, and add it again."
			}
		default:
			row.Goes, row.Says = a.phoneAddrStands(pa, d, live[l])
			row.Relays = a.phoneCarriers(pa.Port, row.SSH, func(_ int, rl network.Relay) bool {
				key := a.phoneRelayKey(rl)
				return key != nil && pa.Carries(key)
			})
		}
		out = append(out, row)
	}
	return out
}

// phoneAddrStands is where the port of the live entry pa answers on its
// kakel d, and what keeps phones from opening it now, "" for nothing.
func (a *app) phoneAddrStands(pa network.PhoneAddr, d network.Device, live network.PhoneAddr) (goes, says string) {
	name, here := a.netKakelName(d), d.ID == a.net.info.Device
	ports, known := a.net.ports.offered[d.ID]
	away := a.net.ports.away[d.ID]
	if here {
		known, away = true, a.serving.server == nil
		ports = nil
		if own := a.net.ports.own.Load(); own != nil {
			ports = *own
		}
	}
	i := slices.IndexFunc(ports, func(p netmember.Port) bool { return p.Name == pa.Port && p.ForPhones() })
	if i >= 0 {
		goes = ports[i].Where()
	}
	switch {
	case !here && !a.net.reached:
		// No relay tells who is online: nothing is known, so nothing is
		// said.
		return goes, ""
	case !here && !a.net.online[d.ID]:
		return goes, capital(name) + " is offline now, so this doesn't answer."
	case i < 0 && (known || a.netSynced1()):
		return goes, capital(name) + " no longer offers " + pa.Port + ". Offer it there again, or delete this address."
	case away && here:
		return goes, settings.EverythingName + " is off on this kakel, so this doesn't answer. Turn it on under Ports this kakel offers."
	case away:
		return goes, settings.EverythingName + " is off on " + name + ", so this doesn't answer. Turn it on there."
	case len(live.Via) == 0:
		return goes, "No relay carries this, so phones can't open it. Tick one."
	case a.net.roster.PhoneNames && pa.Name != "" && live.Name == "":
		return goes, "Another address is called " + pa.Name + " too, so the name works for neither. Change one of them."
	}
	return goes, ""
}

// phoneMapKakels are the kakels with ports that can have an address, this
// one first, and then by name.
func (a *app) phoneMapKakels() []NetPhoneKakel {
	r, p := a.net.roster, &a.net.ports
	var out []NetPhoneKakel
	for _, d := range r.Devices {
		ports := p.offered[d.ID]
		if d.ID == a.net.info.Device {
			ports = nil
			if own := p.own.Load(); own != nil {
				ports = *own
			}
		}
		k := NetPhoneKakel{ID: d.ID, Name: a.netKakelName(d)}
		for _, q := range ports {
			if !q.ForPhones() {
				continue
			}
			at, note := phoneAddrFree(r.PhoneAddrs, d.ID, q)
			np := NetPhonePort{Name: q.Name, Where: q.Where(), Addr: at, Note: note,
				SSH: network.PhoneAddr{Port: q.Name}.SSH() || strings.HasSuffix(q.Addr, ":22")}
			if r.PhoneNames {
				np.DNS = netmember.PhoneNameFor(q.Name, k.Name, r.PhoneAddrs)
			}
			k.Ports = append(k.Ports, np)
		}
		if len(k.Ports) > 0 {
			out = append(out, k)
		}
	}
	slices.SortStableFunc(out, func(x, y NetPhoneKakel) int {
		if hx, hy := x.ID == a.net.info.Device, y.ID == a.net.info.Device; hx != hy {
			if hx {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out
}

// phoneAddrFree is the address the port p of the kakel device gets in the
// map addrs: at its own port, on the address the kakel has already when
// that is free there, else on the first address nobody has. note says why
// it has another port than its own, as 443 and 53 can't be had. It is ""
// when every address is taken.
func phoneAddrFree(addrs []network.PhoneAddr, device string, p netmember.Port) (at, note string) {
	_, ps, _ := net.SplitHostPort(p.Addr)
	port, err := strconv.ParseUint(ps, 10, 16)
	if err != nil {
		return "", ""
	}
	switch port {
	case 443:
		port, note = 8443, "Port 443 is kept for HTTPS, so this is at port 8443."
	case 53:
		port, note = 5353, "Port 53 is the tunnel's name server, so this is at port 5353."
	}
	used := map[netip.AddrPort]bool{}
	ips := map[netip.Addr]bool{}
	var own []netip.Addr
	for _, pa := range addrs {
		ip := pa.Addr.Addr().Unmap().WithZone("")
		used[netip.AddrPortFrom(ip, pa.Addr.Port())], ips[ip] = true, true
		if pa.Device == device && network.ServiceAddrOK(pa.Addr) {
			own = append(own, ip)
		}
	}
	slices.SortFunc(own, netip.Addr.Compare)
	free := func(ip netip.Addr) bool { return !used[netip.AddrPortFrom(ip, uint16(port))] }
	var rest []netip.Addr
	for i := 2; i < 255; i++ {
		ip := netip.AddrFrom4([4]byte{10, 98, 99, byte(i)})
		if !ips[ip] {
			own = append(own, ip)
		} else {
			rest = append(rest, ip)
		}
	}
	for _, ip := range append(own, rest...) {
		if free(ip) {
			return netip.AddrPortFrom(ip, uint16(port)).String(), note
		}
	}
	return "", ""
}
