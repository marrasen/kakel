package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// What a phone may use of kakel in its browser (review/phone-kakel-plan.md,
// "What the user sees"): the step Computers of Add a phone, What it can use…
// on a phone's row, the last step that pairs its browser, Unlock, and Phones
// reach kakel through, the hubs ticked to show kakel on the phones.

// Which computers a phone may use, as the step Computers asks.
const (
	// NetUseAll is all the user's computers, also ones added later.
	NetUseAll = "all"
	// NetUseOnly is those ticked.
	NetUseOnly = "only"
	// NetUseNone is none: the phone opens only the programs picked.
	NetUseNone = "none"
)

// The intents of kakel on the phone.
type (
	// NetworkPhoneUse opens What it can use… of the phone ID.
	NetworkPhoneUse struct{ ID string }
	// NetworkPhoneUnlock unlocks the phone ID, locked after too many wrong
	// PINs.
	NetworkPhoneUnlock struct{ ID string }
	// NetworkKakelHub ticks the hub at Relay to show kakel on the phones, or
	// unticks it.
	NetworkKakelHub struct {
		Relay string
		On    bool
	}
	// NetworkPhoneCodeAgain goes back from the last step to the WireGuard
	// code of the hub its code goes through: the phone scanned it before
	// the hub showed kakel.
	NetworkPhoneCodeAgain struct{}
)

// NetPhoneUse is what the step Computers asks, and What it can use….
type NetPhoneUse struct {
	// Use is NetUseAll, NetUseOnly or NetUseNone, Only the computers
	// ticked under Only these, by device ID, and PIN whether a PIN is asked
	// for.
	Use  string
	Only []string
	PIN  bool
	// Computers are the network's, this one first.
	Computers []NetPhoneComputer
	// Programs are what the phones open now, as "T3 Code on cabin", where
	// Other programs asks nothing: they are the same for every phone.
	Programs []string
	// OldCode names the hubs whose address for kakel the phone's WireGuard
	// codes lack, in What it can use…: they are shown again.
	OldCode []string
}

// NetPhoneComputer is a computer the step Computers lists.
type NetPhoneComputer struct {
	ID, Name string
	// Here says it is this computer, and Old that its kakel is too old to
	// be used from the phone.
	Here, Old bool
}

// NetPhonePair is the last step, kakel on the phone.
type NetPhonePair struct {
	// Text is the code, "" while none can pair; Hub is what the hub it goes
	// through is called.
	Text NetPhoneText
	Hub  string
	// Why says why no browser can pair now, "" while one can. Hubs are the
	// hubs to tick here, where none shows kakel.
	Why  string
	Hubs []NetKakelHub
	// Warn says what keeps the page from opening on the phone now, before it
	// scans: the hub can't reach this computer, or Everything is off.
	Warn []string
	// OldCode says the phone scanned its WireGuard code before the hub
	// showed kakel: that code is to be shown again first.
	OldCode bool
	// Browsers are those that paired at this step, Full says no more may,
	// and Failed why the last couldn't be signed in.
	Browsers []NetPhoneBrowser
	Full     bool
	Failed   string
	// Others are the other hubs the phone has codes for that show kakel, by
	// name: the code pairs through Hub alone.
	Others []string
	// Ticked are the hubs ticked as the phone was added, by name.
	Ticked []string
	// PIN says the phone asks for a PIN, NewPIN that the browser that
	// pairs chooses a new one, and Chosen that a browser chose it at this
	// step: the next ones are asked for that one.
	PIN, NewPIN, Chosen bool
}

// NetPhoneBrowser is a browser that paired.
type NetPhoneBrowser struct {
	Name string
	At   time.Time
}

// NetKakelHub is a hub under Phones reach kakel through.
type NetKakelHub struct {
	// Address is the relay's, and Name what it is called.
	Address, Name string
	// On says it shows kakel on the phones. Rented says kakel doesn't take it
	// for one of the user's own computers, and Never that it was never
	// ticked: it starts unticked.
	On, Rented, Never bool
}

// phoneUse is what the step Computers asks, as chosen.
type phoneUse struct {
	kind string
	only []string
	pin  bool
}

// phoneUseNew is what the step Computers starts with: all the computers, and
// a PIN.
func phoneUseNew() phoneUse { return phoneUse{kind: NetUseAll, pin: true} }

// phoneUseStart is what Add a phone starts with. Tests of what came before
// the step Computers give another.
var phoneUseStart = phoneUseNew

// phoneUseOf is what the step asks for the phone's entry k, nil for none.
func phoneUseOf(k *network.PhoneKakel) phoneUse {
	switch {
	case k == nil || !k.Read():
		return phoneUse{kind: NetUseNone, pin: true}
	case k.All:
		return phoneUse{kind: NetUseAll, pin: !k.NoPIN}
	case len(k.Devices) == 0:
		return phoneUse{kind: NetUseNone, pin: !k.NoPIN}
	}
	return phoneUse{kind: NetUseOnly, only: slices.Clone(k.Devices), pin: !k.NoPIN}
}

// kakel reports whether u lets the phone open kakel.
func (u phoneUse) kakel() bool { return u.kind == NetUseAll || u.kind == NetUseOnly && len(u.only) > 0 }

// phoneUseCheck says what is wrong with u, nil for nothing.
func (a *app) phoneUseCheck(u phoneUse) error {
	switch u.kind {
	case NetUseAll, NetUseNone:
		return nil
	case NetUseOnly:
		if len(u.only) == 0 {
			return errors.New("tick a computer under Only these, or choose None")
		}
		r := a.net.roster
		for _, d := range u.only {
			if _, in := r.Device(d); r == nil || !in {
				return errors.New("a computer ticked is no longer in the network: look again")
			}
		}
		return nil
	}
	return fmt.Errorf("choose which computers the phone may use")
}

// phoneUseState is what the step Computers of add shows.
func (a *app) phoneUseState(add *phoneAdding) *NetPhoneUse {
	r, m := a.net.roster, a.net.m
	out := &NetPhoneUse{Use: add.use.kind, Only: slices.Clone(add.use.only), PIN: add.use.pin}
	if r == nil || m == nil {
		return out
	}
	page := m.PageKakels()
	me := a.net.info.Device
	for _, d := range r.Devices {
		c := NetPhoneComputer{ID: d.ID, Name: a.netKakelName(d), Here: d.ID == me, Old: !page[d.ID]}
		if c.Here {
			out.Computers = append([]NetPhoneComputer{c}, out.Computers...)
		} else {
			out.Computers = append(out.Computers, c)
		}
	}
	if !add.asksFor || add.edit {
		for _, pa := range r.LivePhoneAddrs() {
			on := a.newsName(pa.Device)
			if on == "" {
				continue
			}
			if w := pa.Port + " on " + on; !slices.Contains(out.Programs, w) {
				out.Programs = append(out.Programs, w)
			}
		}
	}
	if add.edit {
		out.OldCode = a.phoneCodeLacks(add.phone.ID)
	}
	return out
}

// phoneOpensKakel reports whether the phone of add opens kakel in its
// browser: its last step pairs a browser, and not the start page.
func (a *app) phoneOpensKakel(add *phoneAdding) bool {
	if !add.show {
		return add.use.kakel()
	}
	if r := a.net.roster; r != nil {
		if k, ok := r.PhoneKakelOf(add.phone.ID); ok {
			return k.All || len(k.Devices) > 0
		}
	}
	return false
}

// hubAtHomeHere reports whether one of the addresses lan, where a hub
// answers at home, is on a network this computer is on now. Tests give
// another.
var hubAtHomeHere = func(lan []string) bool {
	ifcs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, at := range lan {
		ap, err := netip.ParseAddrPort(at)
		if err != nil || !ap.Addr().Unmap().IsPrivate() {
			continue
		}
		for _, ifc := range ifcs {
			n, ok := ifc.(*net.IPNet)
			if ok && n.IP.IsPrivate() && n.Contains(ap.Addr().Unmap().AsSlice()) {
				return true
			}
		}
	}
	return false
}

// hubOwn reports whether kakel takes the relay rl of r for one of the user's
// own computers, as a hub ticked to show kakel when the first phone that
// opens kakel is added. Whoever runs a hub could use the user's computers
// through the phones, so where kakel can't tell, it isn't:
//
//   - a hub in a kakel of the network that is a laptop or desktop is;
//   - a hub in a server kakel is when it answers at home on a network this
//     computer is on now: a home server behind the router;
//   - a relay on its own, as kakel-relay on a rented server, a hub in a
//     server kakel elsewhere, and a relay from before hubs are not.
func (a *app) hubOwn(r *network.Roster, rl network.Relay) bool {
	if rl.Hub == nil || rl.Hub.Device == "" {
		return false
	}
	d, in := r.Device(rl.Hub.Device)
	switch {
	case !in:
		return false
	case d.Role == network.RoleAdmin:
		return true
	}
	return a.net.m != nil && hubAtHomeHere(a.net.m.HubLAN(rl.Address))
}

// phoneWith is what add sets for kakel on the phone as it adds it: its
// entry, and with no hub showing kakel yet, the user's own hubs that run
// WireGuard, ticked in the same version.
func (a *app) phoneWith(add *phoneAdding) netmember.PhoneWith {
	u := add.use
	if !u.kakel() {
		return netmember.PhoneWith{}
	}
	with := netmember.PhoneWith{Kakel: &network.PhoneKakel{All: u.kind == NetUseAll, NoPIN: !u.pin}}
	if !with.Kakel.All {
		with.Kakel.Devices = slices.Clone(u.only)
	}
	with.Hubs = a.ownHubsToTick()
	return with
}

// hubIsOwn is hubOwn, for a test to stand in for.
var hubIsOwn = (*app).hubOwn

// ownHubsToTick are the hubs ticked to show kakel as the first phone that
// opens kakel is added, or given that in What it can use…: with no hub
// showing kakel yet, the user's own that run WireGuard and were never ticked
// or unticked.
func (a *app) ownHubsToTick() []string {
	r := a.net.roster
	if r == nil || len(r.LiveKakelHubs()) > 0 {
		return nil
	}
	var out []string
	for _, rl := range r.Relays {
		if _, had := r.KakelHubEntry(rl.Address); !had && rl.WireGuard.LiveWG() && hubIsOwn(a, r, rl) {
			out = append(out, rl.Address)
		}
	}
	return out
}

// phoneTickedSaid notes the hubs with ticked as the phone of add was added,
// for its last step to say, and in the Window Log.
func (a *app) phoneTickedSaid(add *phoneAdding, with netmember.PhoneWith) {
	add.ticked = nil
	for _, h := range with.Hubs {
		name := a.phoneRelayName(h)
		add.ticked = append(add.ticked, name)
		log.Printf("network: %s shows kakel on your phones now, ticked as the first phone that opens kakel was added", capital(name))
	}
}

// phoneCodesKakel are the hubs' addresses for kakel that the codes of add
// send into their tunnels.
func (a *app) phoneCodesKakel(add *phoneAdding) []netip.Addr {
	r := a.net.roster
	if r == nil {
		return nil
	}
	var out []netip.Addr
	for _, c := range add.codes {
		if at, ok := r.KakelHubOf(c.addr); ok && !slices.Contains(out, at) {
			out = append(out, at)
		}
	}
	return out
}

// phoneCodeLacks names the hubs that show kakel whose address the codes of
// the phone id don't send into their tunnels, as its record says: a phone
// added by an older kakel, or before the hub was ticked. None for a phone
// that opens no kakel.
func (a *app) phoneCodeLacks(id string) []string {
	r := a.net.roster
	if r == nil {
		return nil
	}
	k, ok := r.PhoneKakelOf(id)
	if !ok || !k.All && len(k.Devices) == 0 {
		return nil
	}
	has := a.net.phoneNames[id].Kakel
	var out []string
	for _, h := range r.LiveKakelHubs() {
		i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == h.Hub })
		if i < 0 || !r.Relays[i].WireGuard.LiveWG() || slices.Contains(has, h.Addr) {
			continue
		}
		out = append(out, a.phoneRelayName(h.Hub))
	}
	return out
}

// phonePairHub is the hub the last step of add pairs through, by Address:
// the first that shows kakel and runs WireGuard, as the phone has a code for
// it. "" for none.
func (a *app) phonePairHub() string {
	r := a.net.roster
	if r == nil {
		return ""
	}
	for _, h := range r.LiveKakelHubs() {
		if i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == h.Hub }); i >= 0 && r.Relays[i].WireGuard.LiveWG() {
			return h.Hub
		}
	}
	return ""
}

// phonePairWhy says why no browser of the phone of add can pair at this
// computer now, "" when one can.
func (a *app) phonePairWhy(add *phoneAdding) string {
	r, name := a.net.roster, add.name
	if r == nil {
		return "This kakel isn't in a network any more."
	}
	k, ok := r.PhoneKakelOf(add.phone.ID)
	switch {
	case !ok:
		return name + " doesn't open kakel yet."
	case !k.Uses(a.net.info.Device):
		return name + " may not use this computer, so its browser can't pair here. Pair it from a laptop or desktop it may use: open Settings › Network there, find " +
			name + " under Phones, and choose ⋯ › Show the codes again…."
	case a.phonePairHub() == "":
		if len(r.Relays) == 1 {
			return "Your hub doesn't show kakel on your phones yet. Tick it below if it runs on a computer you own. Whoever runs it could use your computers through your phones."
		}
		return "No hub shows kakel on your phones yet. Tick one below that runs on a computer you own. Whoever runs it could use your computers through your phones."
	}
	return ""
}

// phonePairStart opens the pairing of the last step of add, where the phone
// opens kakel: with the admin key from the secrets, which signs each browser
// into the roster. Where none can pair now, the step says why.
func (a *app) phonePairStart(add *phoneAdding) {
	if add.pair != nil || add.pairing || !a.phoneOpensKakel(add) || a.phonePairWhy(add) != "" {
		return
	}
	m, hub := a.net.m, a.phonePairHub()
	addr, _ := a.net.roster.KakelHubOf(hub)
	if a.phoneOldCode(add, hub, addr) {
		// The phone can't reach the address yet: its code comes first.
		return
	}
	k, _ := a.net.roster.PhoneKakelOf(add.phone.ID)
	id, name := add.phone.ID, add.name
	add.pairing = true
	a.withSecretsOr("Couldn't pair "+name+"'s browser", func(v *secrets.Vault) error {
		add.pairing = false
		if a.net.adding != add || a.net.m != m || add.pair != nil {
			return nil
		}
		admin, err := a.netAdminKey(v)
		if err != nil {
			return err
		}
		told := func() {
			select {
			case a.events <- func() {
				if a.net.adding == add {
					a.phonePaired(add)
					a.showNetwork()
				}
			}:
			case <-add.ctx.Done():
			}
		}
		sign := func(ctx context.Context, b network.PhoneBrowser, pin string) error {
			return a.phonePairSign(ctx, m, admin, id, name, b, pin)
		}
		add.pair, add.pairHub = newPhonePair(id, hub, addr, !k.NoPIN, sign, told), hub
		a.net.pairs.set(add.pair)
		log.Printf("network: shows the code that pairs %s's browser, through %s", name, a.phoneRelayName(hub))
		a.showNetwork()
		return nil
	}, func() { add.pairing = false; a.showNetwork() })
}

// phonePairSign signs the browser b of the phone id, called name, into the
// roster, with the PIN pin where it isn't "", as one change signed with admin.
// The browser is then in at this computer without being asked for the PIN,
// as one that just gave it: its 15 minutes run from when it goes out of
// sight, and the connection it pairs on puts it in sight as it joins. It
// runs on serve's goroutine.
func (a *app) phonePairSign(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey, id, name string, b network.PhoneBrowser, pin string) error {
	err := a.net.mu.DoNow(ctx, func(ctx context.Context) error { return m.PairPhoneBrowser(ctx, admin, id, b, pin) })
	if err != nil {
		log.Printf("network: couldn't pair %s on %s: %v", b.Browser, name, err)
		return err
	}
	if k, ok := m.PhoneKakel(id); ok && k.PIN != nil {
		a.net.page.remember(pageBrowser{id, string(sshKeyOf(b.Key))}, k.PIN.Salt, a.net.page.clock())
	}
	log.Printf("network: paired %s on %s, through the hub at %s", b.Browser, name, b.Hub)
	return nil
}

// phonePaired takes what the pairing of add says changed, on the program's
// goroutine.
func (a *app) phonePaired(add *phoneAdding) {
	if add.pair == nil {
		return
	}
	a.phoneRosterNow(a.net.m)
}

// phonePairEnd closes the pairing of add, as its step closes: no browser
// pairs any more, and the secret is wiped.
func (a *app) phonePairEnd(add *phoneAdding) {
	if add.pair == nil {
		return
	}
	add.pair.close()
	a.net.pairs.set(nil)
	add.pair = nil
}

// phonePairState is the last step of add, kakel on the phone.
func (a *app) phonePairState(add *phoneAdding) *NetPhonePair {
	out := &NetPhonePair{Ticked: slices.Clone(add.ticked), NewPIN: add.show}
	r := a.net.roster
	if r == nil {
		return out
	}
	k, _ := r.PhoneKakelOf(add.phone.ID)
	out.PIN = !k.NoPIN
	out.Why = a.phonePairWhy(add)
	if a.phonePairHub() == "" {
		out.Hubs = a.kakelHubsState()
	}
	hub := add.pairHub
	if hub == "" {
		hub = a.phonePairHub()
	}
	if hub != "" {
		for _, c := range add.codes {
			if _, on := r.KakelHubOf(c.addr); on && c.addr != hub && !slices.Contains(out.Others, a.phoneRelayName(c.addr)) {
				out.Others = append(out.Others, a.phoneRelayName(c.addr))
			}
		}
		out.Hub = a.phoneRelayName(hub)
		at, _ := r.KakelHubOf(hub)
		out.OldCode = a.phoneOldCode(add, hub, at)
	}
	if p := add.pair; p != nil && !out.OldCode {
		out.Text = NetPhoneText{read: p.code}
		paired, full, failed := p.state()
		for _, b := range paired {
			out.Browsers = append(out.Browsers, NetPhoneBrowser{Name: b.browser, At: b.at})
		}
		out.Full, out.Failed = full, failed
		p.mu.Lock()
		out.Chosen = p.chosen
		p.mu.Unlock()
	}
	if out.Why == "" && hub != "" {
		if h := a.net.relays[hub]; h == nil || !h.reached {
			out.Warn = append(out.Warn, capital(out.Hub)+" can't reach this computer now, so kakel won't open on the phone until it can. Check that this computer is online.")
		}
		if !a.net.phones.isOn() {
			out.Warn = append(out.Warn, "Everything is off on this computer, so kakel won't open on the phone. Turn it on in Settings › Everything.")
		}
	}
	return out
}

// phoneOldCode reports whether add showed the phone a code for the hub at
// hub without its address for kakel, at: the hub was ticked after.
func (a *app) phoneOldCode(add *phoneAdding, hub string, at netip.Addr) bool {
	return !slices.Contains(add.kakelIn, at) && slices.ContainsFunc(add.codes, func(c phoneCodeAt) bool { return c.addr == hub })
}

// phoneCodeAgain goes back from the last step to the code of the hub the
// pairing goes through, which the phone scanned without its address for
// kakel: the code holds it now.
func (a *app) phoneCodeAgain() {
	add := a.net.adding
	if add == nil || add.step <= len(add.codes) || a.net.busy != "" {
		return
	}
	hub := add.pairHub
	if hub == "" {
		hub = a.phonePairHub()
	}
	i := slices.IndexFunc(add.codes, func(c phoneCodeAt) bool { return c.addr == hub })
	if i < 0 {
		return
	}
	a.phonePairEnd(add)
	if add.again == nil {
		add.again = map[int]bool{}
	}
	add.step = i + 1
	add.again[add.step], add.reached[add.step] = true, false
	if at, ok := a.net.roster.KakelHubOf(hub); ok && !slices.Contains(add.kakelIn, at) {
		add.kakelIn = append(add.kakelIn, at)
	}
	log.Printf("network: shows %s's code for %s again, with its address for kakel", add.name, a.phoneRelayName(hub))
}

// phoneLeftUnpaired says in the Window Log what is left where add closed
// before a browser of a phone that opens kakel paired: the phone is in the
// network, and its row says how to pair it, or remove it.
func (a *app) phoneLeftUnpaired(add *phoneAdding) {
	if add.edit || add.phone.ID == "" || !a.phoneOpensKakel(add) {
		return
	}
	if k, ok := a.net.roster.PhoneKakelOf(add.phone.ID); ok && len(k.Keys) == 0 {
		log.Printf("network: %s is in the network, and no browser of it is paired with kakel yet: choose Show the codes again… from its menu to pair one, or Remove from network…", add.name)
	}
}

// kakelHubsState are the hubs under Phones reach kakel through, in the
// roster's order.
func (a *app) kakelHubsState() []NetKakelHub {
	r := a.net.roster
	if r == nil {
		return nil
	}
	names := r.RelayNames()
	var out []NetKakelHub
	for i, rl := range r.Relays {
		_, had := r.KakelHubEntry(rl.Address)
		_, on := r.KakelHubOf(rl.Address)
		out = append(out, NetKakelHub{Address: rl.Address, Name: names[i], On: on, Never: !had, Rented: !hubIsOwn(a, r, rl)})
	}
	return out
}

// kakelHubTick ticks the hub at addr to show kakel on the phones, or unticks
// it. At the last step of Add a phone, a hub ticked there opens the pairing.
func (a *app) kakelHubTick(addr string, on bool) {
	r := a.net.roster
	if r == nil || a.net.busy != "" {
		return
	}
	if _, now := r.KakelHubOf(addr); now == on {
		return
	}
	name := a.phoneRelayName(addr)
	what := "Couldn't tick " + name
	busy := "Ticking " + name + "…"
	if !on {
		what, busy = "Couldn't untick "+name, "Unticking "+name+"…"
	}
	a.netWithAdmin(what, busy, func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
		_, err := m.TickKakelHub(ctx, admin, addr, on)
		return err
	}, func(err error) {
		if err != nil {
			log.Printf("network: %s: %v", strings.ToLower(what[:1])+what[1:], err)
			a.failed(what, capital(err.Error())+".")
			return
		}
		a.phoneRosterNow(a.net.m)
		if add := a.net.adding; add != nil && add.step > len(add.codes) {
			a.phonePairStart(add)
		}
	})
}

// phoneUseOpen opens What it can use… of the phone id.
func (a *app) phoneUseOpen(id string) {
	name := a.phoneNameOf(id)
	p, ok := a.phoneActs("Couldn't change what "+name+" can use", id)
	if !ok {
		return
	}
	k := p.Kakel
	if k != nil && !k.Read() {
		a.failed("Couldn't change what "+name+" can use", "A newer kakel wrote what "+name+" may use. Update kakel here to change it.")
		return
	}
	ctx, cancel := context.WithCancel(a.net.ctx)
	a.net.phoneAdds++
	use := phoneUseOf(k)
	if k == nil {
		use = phoneUseNew()
	}
	a.net.adding = &phoneAdding{seq: a.net.phoneAdds, ctx: ctx, cancel: cancel, turn: make(chan struct{}, 1), reached: map[int]bool{}, known: map[string]int64{},
		phone: p, name: name, title: "What " + name + " can use", edit: true, use: use}
	a.netProblem("phone", nil)
}

// phoneUseSave saves What it can use… of the phone of add. Where the phone
// then opens kakel and has no browser paired, no PIN chosen where one is
// asked for, or WireGuard codes without a hub's address for kakel, its codes
// show again.
func (a *app) phoneUseSave(add *phoneAdding) {
	id, name, u := add.phone.ID, add.name, add.use
	r := a.net.roster
	if r == nil {
		return
	}
	p, in := r.Phone(id)
	if !in {
		a.netProblem("phone", fmt.Errorf("%s is not in the network any more", name))
		return
	}
	if p.Kakel == nil && !u.kakel() {
		a.phoneDone()
		return
	}
	all, devices := u.kind == NetUseAll, []string(nil)
	if u.kind == NetUseOnly {
		devices = slices.Clone(u.only)
	}
	what := "Couldn't change what " + name + " can use"
	// As adding a phone does: with no hub showing kakel yet, the user's own
	// are ticked in the same version, so the codes shown after are scanned
	// once.
	var hubs []string
	if u.kakel() {
		hubs = a.ownHubsToTick()
	}
	a.netWithAdmin(what, "Saving what "+name+" can use…", func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
		return m.SetPhoneKakel(ctx, admin, id, all, devices, u.pin, hubs)
	}, func(err error) {
		if a.net.adding != add {
			if err != nil {
				log.Printf("network: %s, whose page is closed: %v", strings.ToLower(what[:1])+what[1:], err)
			}
			return
		}
		if err != nil {
			a.netProblem("phone", err)
			return
		}
		a.phoneRosterNow(a.net.m)
		log.Printf("network: %s may use %s now", name, a.phoneUseWords(id))
		a.phoneDone()
		var ticked []string
		for _, h := range hubs {
			if _, on := a.net.roster.KakelHubOf(h); on {
				ticked = append(ticked, a.phoneRelayName(h))
				log.Printf("network: %s shows kakel on your phones now, ticked as %s was given computers to use", capital(a.phoneRelayName(h)), name)
			}
		}
		if a.phoneNeedsCodes(id) {
			a.phoneCodesAgain(id)
			if add := a.net.adding; add != nil && add.phone.ID == id {
				add.ticked = ticked
			}
		}
	})
}

// phoneNeedsCodes reports whether the phone id opens kakel, and its codes
// are to be shown again for it: no browser of it is paired, no PIN is chosen
// where one is asked for, or its WireGuard codes lack a hub's address.
func (a *app) phoneNeedsCodes(id string) bool {
	r := a.net.roster
	if r == nil {
		return false
	}
	k, ok := r.PhoneKakelOf(id)
	if !ok || !k.All && len(k.Devices) == 0 {
		return false
	}
	return len(k.Keys) == 0 || !k.NoPIN && k.PIN == nil || len(a.phoneCodeLacks(id)) > 0
}

// phoneUseWords says which computers the phone id may use, for its row:
// "all your computers", "laptop and nas", or "programs only".
func (a *app) phoneUseWords(id string) string {
	r := a.net.roster
	if r == nil {
		return ""
	}
	k, ok := r.PhoneKakelOf(id)
	switch {
	case !ok || !k.All && len(k.Devices) == 0:
		return "programs only"
	case k.All:
		return "all your computers"
	}
	var names []string
	for _, d := range k.Devices {
		names = append(names, a.kakelCalled(d))
	}
	return wordsAnd(names)
}

// phoneUnlock unlocks the phone id, locked after too many wrong PINs.
func (a *app) phoneUnlock(id string) {
	name := a.phoneNameOf(id)
	what := "Couldn't unlock " + name
	if _, ok := a.phoneActs(what, id); !ok {
		return
	}
	m := a.net.m
	a.net.busy = "Unlocking " + name + "…"
	a.netStep(func(ctx context.Context) error {
		if err := m.UnlockPhone(id); err != nil {
			return err
		}
		return m.SyncAll(ctx)
	}, func(err error) {
		a.net.busy = ""
		if err != nil {
			log.Printf("network: couldn't unlock %s: %v", name, err)
			a.failed(what, capital(err.Error())+".")
			return
		}
		log.Printf("network: unlocked %s: its PIN may be tried again", name)
	})
}

// phoneKakelState fills in what the row of the phone n says of kakel on it.
// page is which kakels take kakel on the phone (netmember.PageKakels).
func (a *app) phoneKakelState(n *NetPhone, p network.Phone, page map[string]bool) {
	r, m := a.net.roster, a.net.m
	if r == nil || m == nil {
		return
	}
	n.Uses = a.phoneUseWords(p.ID)
	k, ok := r.PhoneKakelOf(p.ID)
	if !ok || !k.All && len(k.Devices) == 0 {
		return
	}
	n.Kakel = true
	n.Unpaired = len(k.Keys) == 0 || !k.NoPIN && k.PIN == nil
	n.OldCode = a.phoneCodeLacks(p.ID)
	if locked, err := m.PhoneLocked(p.ID); err == nil {
		n.Locked = locked
	}
	for _, d := range r.Devices {
		if k.Uses(d.ID) && !page[d.ID] {
			n.Old = append(n.Old, a.netKakelName(d))
		}
	}
}
