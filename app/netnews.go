package app

import (
	"cmp"
	"log"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// What is told of the changes of the network, with who signed each: an admin
// key alone can make them, and whoever has a computer of the user's has its
// key. No change that touches the user is silent.

// Whoever works against the user may change the network without end, so only
// newsMost notices come within newsWithin. Then one says that it goes on, and
// the rest are in the Window Log.
const (
	newsMost   = 6
	newsWithin = 10 * time.Minute
)

// netChanged tells what the versions from was to now did to the network. What
// was done on this computer is said where it was done.
func (a *app) netChanged(was, now *network.Roster) {
	m := a.net.m
	if m == nil || was == nil || now == nil || was.Network != now.Network {
		return
	}
	for _, n := range m.News(was, now) {
		hub := n.Kind == netmember.NewsHub
		if hub && n.Edit != network.HubAdded && n.Edit != network.HubElsewhere {
			a.netTell()
		}
		if s := a.net.gone[n.Was]; s != "" && a.net.gone[n.Device.ID] == "" {
			// What it is called may come only after its new keys.
			a.net.gone[n.Device.ID] = s
		}
		title, body := a.newsWords(n)
		if n.By == a.net.info.Device || n.Here {
			log.Printf("network: %s. %s", title, body)
			continue
		}
		if !hub && a.net.info.Role != network.RoleAdmin {
			// A server has nobody in front of it.
			log.Printf("network: %s. %s", title, body)
			continue
		}
		a.tellNews(title, body, n)
	}
}

// tellNews says one change in a notice, or, when there are too many of them,
// once that they go on.
func (a *app) tellNews(title, body string, n netmember.News) {
	at := time.Now()
	if at.Sub(a.net.newsAt) > newsWithin {
		a.net.newsAt, a.net.newsSaid = at, 0
	}
	a.net.newsSaid++
	switch {
	case a.net.newsSaid <= newsMost:
		a.notify(title, body, "")
		return
	case a.net.newsSaid == newsMost+1:
		who, it := "Somebody", "the computer that does"
		if s := a.newsName(n.By); n.By != "" && s != "" {
			who, it = s, s
		}
		a.failed(who+" keeps changing "+hubNetName(a.net.info.Name), "The Window Log has every change. "+
			"If that isn't you, remove "+it+" from the network with your recovery sheet, and look at who else is in it.")
	}
	log.Printf("network: %s. %s", title, body)
}

// newsBy is the computer that signed n, "" when none is known.
func (a *app) newsBy(n netmember.News) string {
	if n.By == "" {
		return ""
	}
	return a.kakelCalled(n.By)
}

// newsName is what the kakel id is called, or was, "" when that isn't known.
func (a *app) newsName(id string) string {
	return cmp.Or(a.kakelNameHere(id), a.net.names[id], a.net.gone[id])
}

// newsWords are the words of n, a change since was.
func (a *app) newsWords(n netmember.News) (title, body string) {
	netw := hubNetName(a.net.info.Name)
	hub := func() string { return a.hubCalledFirst(n.Hub) }
	name := func() string { return a.kakelListed(n.Device.ID) }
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
		where := "The relay at " + n.Hub.Where()
		undo = "put the relays right"
		switch n.Edit {
		case network.HubAdded:
			title, undo = where+" was added to "+netw, "take that relay off"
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
	case netmember.NewsAdminKey:
		title = netw + " has an admin key that belongs to none of your computers"
		body = "Whoever has it can change the network, and removing a computer doesn't take it off. Your recovery sheet does. "
		undo = "use your recovery sheet for that, which takes the key off too"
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
