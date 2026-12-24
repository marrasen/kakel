package app

import (
	"log"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/network"
)

// A new hub in another place than the old one (#475). The roster keeps the old
// hub's name, as robin-home.example.net, and that leads to the old place's
// router: a computer away from both looks for the hub there, and never finds it.
// So, as this computer takes the hub over, the old name is looked up, and
// compared with this place's own address on the internet: the one its router
// showed, typed when the hub was set up here, or on the page that makes it the
// hub. Where they differ, the page says so before it goes on, and the new
// recovery sheet's page again, with what to do. After the hub is known by
// another name, the Network page says which computers haven't come to it yet,
// and what to do on each.

// NetworkNewHubWAN is this place's address on the internet, as its router
// shows it, typed on the page that makes this computer the hub.
type NetworkNewHubWAN struct{ WAN string }

// NetHubMoved is the hub, taken over in another place, known by another name
// now: the computers that haven't come to it since.
type NetHubMoved struct {
	// Name is the hub's name now, and Old the one they look for it at, an
	// address with no name where OldIsAddress says so.
	Name, Old    string
	OldIsAddress bool
	// Laptops are the laptops and desktops that haven't come, and Servers
	// the servers.
	Laptops, Servers []string
}

// hubLookOld looks up where the old hub's name leads, for b, off the program's
// goroutine.
func (a *app) hubLookOld(b *becoming) {
	host := oldHubName(b.old)
	if host == "" {
		return
	}
	if at, err := netip.ParseAddr(host); err == nil {
		// Found by an address with no name: that is where it was.
		b.oldAt, b.oldLooked = []netip.Addr{at}, true
		return
	}
	look := lookupName(a.ctx, host)
	go func() {
		at, err := look()
		a.toLoop(func() {
			if a.hub.becoming != b {
				return
			}
			if err != nil {
				log.Printf("hub: look up %s, the old hub's name: %v", host, err)
			}
			b.oldAt, b.oldLooked = publicIn(at, false), true
			a.showNetwork()
		})
	}()
}

// oldHubName is the name on the internet the hub rl is found by, or the address
// on the internet where it has none, "" for neither.
func oldHubName(rl network.Relay) string {
	if rl.Hub == nil || len(rl.Hub.Hosts) == 0 {
		return ""
	}
	host := rl.Hub.Hosts[0]
	if at, err := netip.ParseAddr(host); err == nil && len(publicIn([]netip.Addr{at}, true)) > 0 || canLookUp(host) {
		return host
	}
	return ""
}

// isAddress says that host is an address, not a name.
func isAddress(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

// hubHereWAN is this place's address on the internet, as its router shows it,
// for b: what was typed on the page, or kept as the hub was set up here. Not
// valid when it isn't known, or isn't one a port forward works with.
func (a *app) hubHereWAN(b *becoming) netip.Addr {
	typed := b.wan
	if typed == "" {
		typed = a.hubKept().WAN
	}
	if w := JudgeWAN(typed, "", hubAtHome(a.hub.port)); w.Kind == WANPublic {
		return w.Addr
	}
	return netip.Addr{}
}

// hubElsewhere says what to do when the old hub's name, for b, leads to another
// place than this one: "" when it doesn't, or that isn't known.
func (a *app) hubElsewhere(b *becoming) string {
	host, here := oldHubName(b.old), a.hubHereWAN(b)
	if host == "" || !here.IsValid() || len(b.oldAt) == 0 || slices.Contains(b.oldAt, here) {
		return ""
	}
	return elsewhereWords(host, b.oldAt, here)
}

// elsewhereWords say that host, the hub's name, leads to at, and not to here,
// this place's address, and what to do.
func elsewhereWords(host string, at []netip.Addr, here netip.Addr) string {
	if isAddress(host) {
		return "Your computers find the hub at " + host + ", the address of the router where it was, and the router here has " + here.String() +
			": this computer is in another place than the old hub. " +
			"After this, give this place's address, or a name for it: Change router and address… under The hub. " +
			"Until computers away from here know where the hub is, they can't reach it. Settings › Network says which, and what to do on each."
	}
	return host + " leads to " + wordsAnd(addrWords(at)) + ", and the router here has " + here.String() +
		": this computer is in another place than the old hub. Your computers look for the hub at " + host + ". " +
		"Turn that name on in the router here (DDNS, on the router's page), and off in the old one. " +
		"If the old hub was stolen, you can't turn it off there: change the password of your dynamic DNS account, and give the new one to the router here. " +
		"Or, after this, give this place's own name: Change router and address… under The hub. " +
		"Until computers away from here know where the hub is, they can't reach it. Settings › Network says which, and what to do on each."
}

// newHubWAN takes this place's address, typed on the page that makes this
// computer the hub, and keeps it as the router's when it is one a port forward
// works with.
func (a *app) newHubWAN(typed string) {
	b := a.hub.becoming
	if b == nil {
		return
	}
	b.wan = strings.TrimSpace(typed)
	if w := JudgeWAN(b.wan, "", hubAtHome(a.hub.port)); w.Kind == WANPublic {
		a.hubKeep(func(k *hubKept) { k.WAN, k.Proven = w.Addr.String(), "" })
	}
	a.showNetwork()
}

// newHubWhere fills in what the page that makes this computer the hub says of
// where the old hub's name leads.
func (a *app) newHubWhere(b *becoming, nh *NetNewHub) {
	nh.Home = oldHubName(b.old)
	if nh.Home == "" || !b.oldLooked || len(b.oldAt) == 0 {
		return
	}
	if !a.hubHereWAN(b).IsValid() {
		// It is asked for, as Create a network does, and stays asked for
		// while it is typed.
		b.askWAN = true
	}
	nh.AskWAN, nh.WAN = b.askWAN, b.wan
	if b.wan != "" {
		nh.WANSays = JudgeWAN(b.wan, "", hubAtHome(a.hub.port)).Says
	}
	nh.Elsewhere = a.hubElsewhere(b)
	if nh.Elsewhere != "" && nh.Elsewhere != b.saidElsewhere {
		b.saidElsewhere = nh.Elsewhere
		log.Printf("hub: %s", nh.Elsewhere)
	}
}

// hubMovedHere notes, as this computer took the hub over from another place,
// what the hub was found by, and when: once it is known by another name, the
// Network page says who hasn't come since.
func (a *app) hubMovedHere(b *becoming) {
	old := oldHubName(b.old)
	if old == "" || a.hubElsewhere(b) == "" {
		return
	}
	a.hubKeep(func(k *hubKept) { k.MovedFrom, k.MovedAt = old, time.Now() })
}

// hubMovedState is who hasn't come to the hub here, taken over in another place,
// since it is known by another name: nil while there is nobody, or it is still
// known by the old one.
func (a *app) hubMovedState() *NetHubMoved {
	k, r := a.hubKept(), a.net.roster
	name := a.hubHome()
	if k.MovedFrom == "" || r == nil || name == "" || name == k.MovedFrom {
		return nil
	}
	// Seen since, as kept on disk: this writes nothing.
	out := &NetHubMoved{Name: homeShown(name), Old: homeShown(k.MovedFrom), OldIsAddress: isAddress(k.MovedFrom)}
	for _, d := range r.Devices {
		switch {
		case d.ID == a.net.info.Device || a.net.online[d.ID] || a.net.seen[d.ID].After(k.MovedAt):
		case d.Role == network.RoleServer:
			out.Servers = append(out.Servers, a.netKakelName(d))
		default:
			out.Laptops = append(out.Laptops, a.netKakelName(d))
		}
	}
	if len(out.Laptops)+len(out.Servers) == 0 {
		return nil
	}
	slices.Sort(out.Laptops)
	slices.Sort(out.Servers)
	return out
}
