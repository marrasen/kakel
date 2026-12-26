package app

import (
	"cmp"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// What is told of the changes of the network, with who signed each: an admin
// key alone can make them, and whoever has a computer of the user's has its
// key. No change that touches the user is silent.

// Many changes come at once when a user sets things up on another computer, so
// only newsMost notices of a kind come within newsWithin. Then one says that
// there are more, and the rest are in the Window Log. Who may come in counts
// apart from the phones' things: no number of those hides it.
//
// Whoever works against the user may change the network without end. Only that
// is said to be odd: newsFlood changes, each heard of on its own, signed by one
// computer within newsWithin. Nobody does that by hand, and a kakel that was
// away hears of many at once, which counts as one.
const (
	newsMost   = 6
	newsWithin = 10 * time.Minute
	newsFlood  = 60
)

// newsCount counts the news since at: the notices of who is in the network and
// of the phones' things, and the changes by who signed them.
type newsCount struct {
	at          time.Time
	who, phones int
	by          map[string]int
}

// newsOfPhones reports whether n is about the phones' things.
func newsOfPhones(n netmember.News) bool {
	switch n.Kind {
	case netmember.NewsPhones, netmember.NewsPhonesOff, netmember.NewsPhoneKeys, netmember.NewsAddrs, netmember.NewsAddrsOff,
		netmember.NewsAddrsChanged, netmember.NewsNames, netmember.NewsNamesOff,
		netmember.NewsPhoneUse, netmember.NewsPhoneBrowsers, netmember.NewsPhoneBrowsersOff, netmember.NewsPhonePIN,
		netmember.NewsPhonePINOff, netmember.NewsKakelHub, netmember.NewsKakelHubOff:
		return true
	}
	return false
}

// netChanged tells what the versions from was to now did to the network. What
// was done on this computer is said where it was done.
func (a *app) netChanged(was, now *network.Roster) {
	m := a.net.m
	if m == nil || now == nil {
		return
	}
	// Noted once all of it is said
	defer a.newsTold(now)
	if was == nil || was.Network != now.Network {
		return
	}
	flood := map[string]bool{}
	for _, n := range m.News(was, now) {
		hub := n.Kind == netmember.NewsHub
		if hub && n.Edit != network.HubAdded && n.Edit != network.HubElsewhere {
			a.netTell()
		}
		if s := a.net.gone[n.Was]; s != "" && a.net.gone[n.Device.ID] == "" {
			// What it is called may come only after its new keys.
			a.net.gone[n.Device.ID] = s
		}
		if n.Kind == netmember.NewsRemoved {
			// Each computer that syncs the secrets lists what it could
			// read (#577).
			a.secretsRemovedNews(was, n)
		}
		// This computer let in to the synced secrets is told so by Secrets
		// itself, and is no warning of a thief here (#475).
		self := n.Kind == netmember.NewsSecrets && n.Device.ID == a.net.info.Device
		if n.By == a.net.info.Device || n.Here || n.Follows || self {
			a.sayNews(n, func(title, body string) { log.Printf("network: %s. %s", title, body) })
			continue
		}
		if !hub && a.net.info.Role != network.RoleAdmin {
			// A server has nobody in front of it.
			a.sayNews(n, func(title, body string) { log.Printf("network: %s. %s", title, body) })
			continue
		}
		first := !flood[n.By]
		a.sayNews(n, func(title, body string) { a.tellNews(title, body, n, first) })
		flood[n.By] = true
	}
}

// newsTold notes that the user was told of every change up to now, once what
// waits for a name before it is said: kakel ending before that tells it as it
// starts again (newsMissed).
func (a *app) newsTold(now *network.Roster) {
	m := a.net.m
	if m == nil || now == nil || !m.Joined() {
		return
	}
	a.newsOnceNamed(nil, func() {
		if a.net.m != m || a.net.ending || slices.Equal(a.net.told, now.Hash()) {
			return
		}
		a.netNames()
		if err := m.KeepNewsTold(now, a.net.gone); err != nil {
			if err.Error() != a.net.toldErr {
				log.Printf("network: couldn't keep which of its news were told, so they may be told again: %v", err)
			}
			a.net.toldErr = err.Error()
			return
		}
		a.net.told, a.net.toldErr = now.Hash(), ""
	})
}

// newsMissed tells, as kakel starts, the news of the network that kakel ended
// before it told of. A kakel that never noted what it told, as an older one,
// starts from what it holds.
func (a *app) newsMissed() {
	m, now := a.net.m, a.net.roster
	if m == nil || now == nil || !m.Joined() {
		return
	}
	was, names, err := m.NewsTold()
	if err != nil {
		log.Printf("network: which of its news were told can't be read: %v", err)
	}
	if was != nil {
		if a.net.gone == nil {
			a.net.gone = map[string]string{}
		}
		for id, name := range names {
			if a.net.gone[id] == "" {
				a.net.gone[id] = name
			}
		}
		if slices.Equal(was.Hash(), now.Hash()) {
			a.net.told = now.Hash()
			return
		}
		log.Printf("network: kakel ended before it told of every change of the network, from version %d to %d", was.Version, now.Version)
	}
	a.netChanged(was, now)
}

// sayNews has say hear the words of n, once the kakels they name have names.
// While that waits, the Window Log has them already, with what is known now:
// kakel may be ended any moment.
func (a *app) sayNews(n netmember.News, say func(title, body string)) {
	ids := []string{n.By}
	if n.Device.ID != "" {
		ids = append(ids, n.Device.ID)
	}
	for _, rl := range []network.Relay{n.Hub, n.Old} {
		if rl.Hub != nil {
			ids = append(ids, rl.Hub.Device)
		}
	}
	for _, pa := range slices.Concat(n.Addrs, n.AddrsWas) {
		ids = append(ids, pa.Device)
	}
	in := a.net.info.Network
	title, body := a.newsWords(n)
	first, more := title, body
	if a.newsOnceNamed(ids, func() {
		// Out of that network meanwhile, what it is called now is not known
		if a.net.info.Network == in {
			title, body = a.newsWords(n)
		}
		say(title, body)
	}) {
		log.Printf("network: %s. %s", first, more)
	}
}

// tellNews says one change in a notice, or, when there are too many of them,
// once that there are more. first says that it is the first that n's signer is
// heard to do now.
func (a *app) tellNews(title, body string, n netmember.News, first bool) {
	c, at := &a.net.news, netmember.Now()
	if at.Sub(c.at) > newsWithin || at.Before(c.at) {
		*c = newsCount{at: at, by: map[string]int{}}
	}
	if !n.ByCode && first {
		if c.by[n.By]++; c.by[n.By] == newsFlood {
			who, it := "Somebody", "the computer that does"
			if s := a.newsName(n.By); n.By != "" && s != "" {
				who, it = s, s
			}
			a.failed(who+" keeps changing "+hubNetName(a.net.info.Name), "It made "+strconv.Itoa(newsFlood)+" changes in ten minutes, and the Window Log has them all. "+
				"If that isn't you, remove "+it+" from the network with your recovery sheet, and look at who else is in it.")
		}
	}
	said := &c.who
	if newsOfPhones(n) {
		said = &c.phones
	}
	*said++
	switch {
	case *said <= newsMost:
		a.notify(title, body, "")
		return
	case *said == newsMost+1 && newsOfPhones(n):
		a.notify("More changes for phones", "The Window Log has every one, with who signed it.", "")
	case *said == newsMost+1:
		a.notify("More changes of "+hubNetName(a.net.info.Name), "The Window Log has every one, with who signed it. Settings › Network shows who is in it now.", "")
	}
	log.Printf("network: %s. %s", title, body)
}

// newsBy is the computer that signed n, "" when none is known.
func (a *app) newsBy(n netmember.News) string {
	if n.By == "" {
		return ""
	}
	return a.kakelTold(n.By)
}

// kakelTold is kakelCalled for the news: where another of the network's
// kakels has the same name, with the start of its device key, as its page
// under Sharing shows it. A thief may call a computer what one of the user's
// is called.
func (a *app) kakelTold(id string) string {
	name := a.kakelCalled(id)
	r := a.net.roster
	if r == nil || !slices.ContainsFunc(r.Devices, func(d network.Device) bool { return d.ID != id && sameCalled(a.newsName(d.ID), name) }) {
		return name
	}
	if d, in := r.Device(id); in {
		return name + " (key " + startOfKey(d) + ")"
	}
	return name + " (" + netmember.Nameless(id) + ")"
}

// sameCalled reports whether two names look the same to a person at a
// glance.
func sameCalled(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// startOfKey is the start of d's device key as a person compares it.
func startOfKey(d network.Device) string {
	s := d.Fingerprint()
	return s[:min(len(s), 19)] + "…"
}

// newsName is what the kakel id is called, or was, "" when that isn't known.
func (a *app) newsName(id string) string {
	return cmp.Or(a.kakelNameHere(id), a.net.names[id], a.net.gone[id])
}

// newsWords are the words of n, a change since was.
func (a *app) newsWords(n netmember.News) (title, body string) {
	netw := hubNetName(a.net.info.Name)
	hub := func() string { return a.hubCalledFirst(n.Hub) }
	name := func() string {
		s := a.kakelTold(n.Device.ID)
		if a.newsName(n.Device.ID) == "" {
			s = capital(s)
		}
		return s
	}
	var phones []string
	for _, id := range n.Phones {
		s := a.phoneNameOf(id)
		if g := a.net.gone[id]; g != "" {
			s = g
		}
		phones = append(phones, s)
	}
	are := "is"
	if len(phones) > 1 {
		are = "are"
	}
	undo := "give the network its hub back"
	switch n.Kind {
	case netmember.NewsHub:
		switch n.Edit {
		case network.HubTaken:
			title, body = hub()+" is "+netw+"'s hub now", "It took the place of "+a.hubCalled(n.Old)+". "
		case network.HubAdded:
			title, undo = hub()+" is a hub of "+netw+" too now", "take that hub off"
		case network.HubDropped:
			title = hub() + " is no longer a hub of " + netw
		case network.HubCert:
			title = hub() + " has a new certificate for its hub"
		case network.HubElsewhere:
			title, body = hub()+" is reached another way as "+netw+"'s hub", hubMovedWords(n.Old, n.Hub)
		}
	case netmember.NewsRelay:
		where := "The hub at " + n.Hub.Where()
		undo = "put the hubs right"
		switch n.Edit {
		case network.HubAdded:
			title, undo = where+" was added to "+netw, "take that hub off"
		case network.HubDropped:
			title = where + " was taken off " + netw
		case network.HubTaken, network.HubCert:
			title = where + " has a new certificate"
		default:
			title = where + " is reached another way"
		}
	case netmember.NewsLetIn:
		title, undo = name()+" was let into "+netw, "remove the one let in too"
		if n.Device.Role == network.RoleAdmin {
			body = "It may open windows on your computers, and change the network. "
		}
	case netmember.NewsRemoved:
		title, undo = name()+" was removed from "+netw, "let "+name()+" in again"
	case netmember.NewsKeys:
		title, undo = name()+" has new keys", "look at who else is in it"
	case netmember.NewsPhones:
		title, undo = capital(wordsAnd(phones))+" "+are+" in "+netw+" now", "remove "+wordsAnd(phones)+" too"
	case netmember.NewsPhonesOff:
		title, undo = capital(wordsAnd(phones))+" "+are+" no longer in "+netw, "add "+wordsAnd(phones)+" again"
		body = "Tunnels from there stopped. "
	case netmember.NewsPhoneKeys:
		title, undo = "New codes for "+wordsAnd(phones), "give new codes from here"
		body = "The old codes stopped working. "
	case netmember.NewsPhoneUse, netmember.NewsPhoneBrowsers, netmember.NewsPhoneBrowsersOff, netmember.NewsPhonePIN,
		netmember.NewsPhonePINOff, netmember.NewsKakelHub, netmember.NewsKakelHubOff:
		title, body, undo = a.newsKakelWords(n, wordsAnd(phones))
	case netmember.NewsAdminKey:
		title = netw + " has an admin key that belongs to none of your computers"
		body = "Whoever has it can change the network, and removing a computer doesn't take it off. Your recovery sheet does. "
		undo = "use your recovery sheet for that, which takes the key off too"
	case netmember.NewsAdminKeyOff:
		title, undo = "An admin key that belonged to none of your computers was taken off "+netw, "look at who else is in it"
	case netmember.NewsAddrs, netmember.NewsAddrsOff, netmember.NewsAddrsChanged:
		title, body = a.newsAddrsWords(n)
		undo = "put the phones' addresses right"
	case netmember.NewsNames:
		title, undo = "Phones open "+netw+"'s addresses by name now", "turn the names off"
	case netmember.NewsNamesOff:
		title, undo = "Phones no longer open "+netw+"'s addresses by name", "turn the names on again"
	case netmember.NewsLine:
		title, undo = name()+"'s keys in "+netw+" changed", "look at who else is in it"
	case netmember.NewsSheet:
		title, undo = netw+" has a new recovery sheet", "look at who else is in it"
		body = "The old one no longer works. "
	case netmember.NewsSecrets:
		title, undo = name()+" may open your synced passwords, notes and SSH keys now", "change the passwords that matter"
	case netmember.NewsSecretsOff:
		title, undo = name()+" may no longer open your synced passwords, notes and SSH keys", "look at who else is in it"
		body = "It keeps those it has. "
	case netmember.NewsOther:
		title, undo = netw+" was changed by a newer kakel", "look at who else is in it"
		body = "This kakel doesn't know what it is. "
		if n.ByCode {
			title, body = netw+" had settings that kakel didn't know", "They were left out. "
		}
	}
	by := a.newsBy(n)
	switch {
	case n.Here && n.ByCode:
		body += "Signed with your recovery sheet on this computer."
	case n.By == a.net.info.Device && by != "":
		body += "Signed on this computer."
	case by != "":
		body += "Signed by " + by + ". If that wasn't you, somebody has " + by + ": remove it from the network, and " + undo + "."
	case n.ByCode:
		body += "Signed with the recovery sheet. If that wasn't you, somebody has your sheet."
	default:
		body += "Signed with an admin key that none of your computers is known to have. If that wasn't you, somebody else has a key of your network."
	}
	return title, body
}

// addrCalled is what an address the phones open is called: "T3 Code of
// robin-desktop at 10.98.99.2:3773".
func (a *app) addrCalled(pa network.PhoneAddr) string {
	s := cmp.Or(pa.Port, "a port") + " of " + a.kakelCalled(pa.Device)
	if pa.Addr.IsValid() {
		s += " at " + pa.Addr.String()
	}
	return s
}

// newsAddrsWords say what n did to the addresses that phones open. The one
// notice of a change names each: where a phone goes is what its user trusts.
func (a *app) newsAddrsWords(n netmember.News) (title, body string) {
	one := len(n.Addrs) == 1
	var says []string
	for i, pa := range n.Addrs {
		s := a.addrCalled(pa)
		if n.Kind != netmember.NewsAddrsChanged {
			says = append(says, s)
			continue
		}
		was := n.AddrsWas[i]
		switch {
		case was.Device != pa.Device || was.Port != pa.Port:
			s = pa.Addr.String() + " goes to " + cmp.Or(pa.Port, "a port") + " of " + a.kakelCalled(pa.Device) + ", and went to " +
				cmp.Or(was.Port, "a port") + " of " + a.kakelCalled(was.Device)
		case was.Name != pa.Name && pa.Name == "":
			s += " has no name any more"
		case was.Name != pa.Name:
			s += " is called " + pa.Name + " now"
		case !slices.EqualFunc(was.Via, pa.Via, slices.Equal):
			s += " is carried by other hubs"
		default:
			s += " changed"
		}
		says = append(says, s)
	}
	switch n.Kind {
	case netmember.NewsAddrs:
		title = "Phones have " + strconv.Itoa(len(says)) + " new addresses"
		if one {
			return "Phones reach " + says[0] + " now", ""
		}
	case netmember.NewsAddrsOff:
		title = "Phones lost " + strconv.Itoa(len(says)) + " addresses"
		if one {
			return "Phones no longer reach " + says[0], ""
		}
	default:
		title = strconv.Itoa(len(says)) + " phone addresses changed"
		if one {
			title = "A phone address changed"
		}
	}
	return title, capital(wordsAnd(says)) + ". "
}

// netNames keeps what the kakels and phones of the roster held are called, for
// the news of them once they are gone.
func (a *app) netNames() {
	r := a.net.roster
	if r == nil {
		return
	}
	if a.net.gone == nil {
		a.net.gone = map[string]string{}
	}
	for _, d := range r.Devices {
		if s := a.newsName(d.ID); s != "" {
			a.net.gone[d.ID] = s
		}
	}
	for _, p := range r.Phones {
		a.net.gone[p.ID] = a.phoneNameOf(p.ID)
	}
}

// newsKakelWords say what n did to kakel on the phones: what phone may use in
// its browser, its browsers and its PIN, or which hub shows kakel. undo is
// what to do when it wasn't the user.
func (a *app) newsKakelWords(n netmember.News, phone string) (title, body, undo string) {
	browsers := func(were string) string {
		if len(n.Browsers) == 1 {
			return "A browser on " + phone + " was " + were
		}
		return strconv.Itoa(len(n.Browsers)) + " browsers on " + phone + " were " + were
	}
	switch n.Kind {
	case netmember.NewsPhoneUse:
		undo = "choose again what " + phone + " may use"
		switch {
		case n.Use == nil:
			return capital(phone) + " no longer opens kakel in its browser", "", undo
		case n.Use.All:
			return capital(phone) + " may use all your computers in its browser now", "", undo
		case len(n.Use.Devices) == 0:
			return capital(phone) + " may use none of your computers in its browser now", "", undo
		}
		var names []string
		for _, d := range n.Use.Devices {
			names = append(names, a.kakelTold(d))
		}
		return capital(phone) + " may use " + wordsAnd(names) + " in its browser now", "", undo
	case netmember.NewsPhoneBrowsers:
		return browsers("paired"), "It may use what " + phone + " may use. ", "remove that browser"
	case netmember.NewsPhoneBrowsersOff:
		return browsers("removed"), "", "pair it again"
	case netmember.NewsPhonePIN:
		if n.Use != nil && n.Use.PIN == nil {
			return capital(phone) + "'s PIN was cleared", "kakel opens on it once a new PIN is chosen. ", "choose a new PIN"
		}
		return capital(phone) + " has a new PIN", "", "choose a new PIN"
	case netmember.NewsPhonePINOff:
		return capital(phone) + " asks for no PIN now", "Whoever has the phone, unlocked, can use your computers in its browser. ", "turn the PIN on again"
	case netmember.NewsKakelHub:
		return a.hubCalledFirst(n.Hub) + " shows kakel on your phones now", "Whoever runs it could use your computers through your phones. ", "untick that hub"
	}
	return a.hubCalledFirst(n.Hub) + " no longer shows kakel on your phones", "", "tick it again"
}
