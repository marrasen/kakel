package app

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/idna"

	"github.com/marrasen/kakel/network"
)

// What the address that a router shows for the internet, and the home's name,
// say of whether the hub can be reached from outside
// (review/network-from-nothing-plan.md, "The first computer"). Nothing is
// asked of anybody but the name looked up.

// WANKind is what kind of address a router shows for the internet.
type WANKind string

// The kinds. A port forward can work with WANPublic, and with WANPrivate once
// the outer router has one too.
const (
	WANEmpty   WANKind = ""
	WANPublic  WANKind = "public"
	WANPrivate WANKind = "private"
	// WANShared is an address the provider shares between customers, and
	// WANIPv6 the newer kind, which many networks don't have.
	WANShared WANKind = "shared"
	WANIPv6   WANKind = "ipv6"
	// WANNone is an address that is no place on the internet.
	WANNone WANKind = "none"
	// WANHome is one of the home's own addresses, and WANWrong no address:
	// nobody goes on with those.
	WANHome  WANKind = "home"
	WANWrong WANKind = "wrong"
)

// WAN is what an address typed as the router's is.
type WAN struct {
	Kind WANKind
	// Says is what that means, and what to do.
	Says NetPhoneLine
	// Addr is the address, when it is one.
	Addr netip.Addr
}

// Goes reports whether the steps go on with it: also with one that can't work,
// which the Network page says again.
func (w WAN) Goes() bool { return w.Kind != WANEmpty && w.Kind != WANHome && w.Kind != WANWrong }

// Dead reports whether no port forward at home can work with it.
func (w WAN) Dead() bool { return w.Kind == WANShared || w.Kind == WANIPv6 || w.Kind == WANNone }

// JudgeWAN says what typed is, the address the router shows for the internet.
// router and here are the router's and this computer's own addresses at home,
// "" when they aren't known.
func JudgeWAN(typed, router, here string) WAN {
	s := strings.Trim(strings.TrimSpace(typed), "[]")
	if s == "" {
		return WAN{}
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		says := "This is not an address. It looks like 192.0.2.44: four numbers with dots."
		if strings.ContainsFunc(s, unicode.IsLetter) && !strings.Contains(s, ":") {
			says = "This is a name, and it goes in a field of its own. Here, type the address: four numbers with dots."
		}
		return WAN{Kind: WANWrong, Says: NetPhoneLine{Text: says, Tone: "bad"}}
	}
	a = a.Unmap().WithZone("")
	w := WAN{Addr: a}
	say := func(kind WANKind, tone, text string) WAN {
		w.Kind, w.Says = kind, NetPhoneLine{Text: text, Tone: tone}
		return w
	}
	switch {
	case a.String() == router:
		return say(WANHome, "bad", "This is your router's address at home. Look for the one it has on the internet.")
	case a.String() == here:
		return say(WANHome, "bad", "This is this computer's address at home. Look for the one your router has on the internet.")
	case cgnat.Contains(a):
		return say(WANShared, "bad", "Your internet provider shares one address between many customers (called CGNAT). A port forward can't work with it.")
	case a.IsPrivate() && a.Is4():
		return say(WANPrivate, "unsure", "This is a private address: your router is behind another router. "+
			"Add the same port forward in that one too, leading to this router, "+a.String()+".")
	case !a.IsGlobalUnicast() || a.IsPrivate() || a.Is4() && (a.As4()[0] == 0 || a.As4()[0] >= 240):
		return say(WANNone, "bad", "This is not an address on the internet, so nobody can come in by it. "+
			"Check that your router is connected to the internet, and look again.")
	case a.Is6():
		return say(WANIPv6, "bad", "This is an IPv6 address, the newer kind. Many networks away from home don't have IPv6, and can't reach it. "+
			"Look for an IPv4 address too: four numbers with dots. With none, a port forward isn't enough.")
	}
	return say(WANPublic, "good", "This is a public address, so a port forward can work.")
}

// nameWithin is how long a home's name is looked up.
const nameWithin = 5 * time.Second

// lookupName is a look at where host leads, for a goroutine beside the program's. What
// looks names up is read here already, on the program's own goroutine: a test puts its
// own there, and takes it back while a look of a kakel that ended may go on.
func lookupName(ctx context.Context, host string) func() ([]netip.Addr, error) {
	look := network.LookupHost
	return func() ([]netip.Addr, error) {
		ctx, cancel := context.WithTimeout(ctx, nameWithin)
		defer cancel()
		return look(ctx, host)
	}
}

// canLookUp reports whether host is a whole name, so that looking it up tells
// something: an address isn't, nor is half a name.
func canLookUp(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	return network.CheckHubHost(host) == nil && strings.Contains(strings.TrimSuffix(host, "."), ".")
}

// typedHost says what is wrong with typed, a name or address typed for the home,
// without looking it up: "" for a name that can be. wan is what the router
// shows.
func typedHost(typed string, wan WAN) NetPhoneLine {
	host := HomeHost(typed)
	a, err := netip.ParseAddr(host)
	switch {
	case typed == "":
		return NetPhoneLine{}
	case host == "" && network.CheckHubHost(typed) == nil && !strings.Contains(strings.TrimSuffix(typed, "."), "."):
		return NetPhoneLine{Text: "A name on the internet has a dot in it, as home.example.com.", Tone: "bad"}
	case host == "":
		return NetPhoneLine{Text: "This is not a name on the internet. It looks like home.example.com.", Tone: "bad"}
	case err == nil && network.PrivateHost(host):
		return NetPhoneLine{Text: "This is not an address on the internet, so nobody can come in from outside by it. " + homeOnlyWords, Tone: "bad"}
	case network.PrivateHost(host):
		return NetPhoneLine{Text: "This name is for use at home only, so nobody can come in from outside by it. " + homeOnlyWords, Tone: "bad"}
	case err == nil && a.Unmap() == wan.Addr:
		return NetPhoneLine{Text: "This is the address your router shows. " + noNameWords, Tone: "unsure"}
	case err == nil && wan.Kind == WANPublic:
		return NetPhoneLine{Text: "This is not the address your router shows, " + wan.Addr.String() + ".", Tone: "unsure"}
	case err == nil:
		return NetPhoneLine{Text: noNameWords, Tone: "unsure"}
	}
	return NetPhoneLine{}
}

// homeOnlyWords say that the steps go on all the same.
const homeOnlyWords = "You can go on, and use the network at home only."

// homeDoubt is what may be wrong with the home's name host, which leads to at
// now, for the hub that keeps k: "" when nothing is. The name is right when it
// leads to the address the router showed, or to the one somebody came in by.
func homeDoubt(host string, at []netip.Addr, err error, k hubKept) NetPhoneLine {
	wan := JudgeWAN(k.WAN, "", "")
	if k.Away && wan.Kind != WANPublic {
		// They came in all the same.
		wan = WAN{}
	}
	four := publicIn(at, false)
	came, _ := netip.ParseAddr(k.Proven)
	said := nameSays(host, at, err, wan, true)
	var gone *net.DNSError
	switch {
	case k.Away && err != nil && !(errors.As(err, &gone) && gone.IsNotFound):
		// This computer is off the internet now, which says nothing of the name.
		return NetPhoneLine{}
	case said.Tone == "good" || err == nil && slices.Contains(four, came):
		return NetPhoneLine{}
	case err == nil && len(four) > 0 && came.IsValid():
		said.Text = host + " leads to " + wordsAnd(addrWords(four)) + ", but your computers last came in at " + came.String() + "."
	case err == nil && len(four) > 0 && wan.Kind == WANPublic:
	default:
		return said
	}
	said.Text += " If your router shows the name's address now, the name is right."
	return said
}

// publicIn are the addresses among at that are on the internet: those of IPv4,
// and with six those of IPv6 too.
func publicIn(at []netip.Addr, six bool) (out []netip.Addr) {
	for _, a := range at {
		a = a.Unmap().WithZone("")
		if a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a) && (six || a.Is4()) && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// addrWords are the addresses at as written.
func addrWords(at []netip.Addr) (out []string) {
	for _, a := range at {
		out = append(out, a.String())
	}
	return out
}

// noNameWords is what having no name costs.
const noNameWords = "When your provider changes the address, computers elsewhere can't find home, and you may have to visit them. You can give a name later."

// nameSays is what looking host up gave, compared with wan, the address the
// router shows. later says it is looked at on the Network page, some time after
// the router was.
func nameSays(host string, at []netip.Addr, err error, wan WAN, later bool) NetPhoneLine {
	shows, on := "your router shows ", " A new name can take some minutes. You can go on: kakel looks again, and says on the Network page if it is still wrong."
	if later {
		shows, on = "your router showed ", ""
	}
	var gone *net.DNSError
	switch {
	case errors.As(err, &gone) && gone.IsNotFound || err == nil && len(at) == 0:
		return NetPhoneLine{Text: host + " has no address. Check the spelling, and that the name is turned on in your router.", Tone: "bad"}
	case err != nil:
		// A name not turned on yet often fails so too, not only a computer off
		// the internet: SERVFAIL, or no answer, for a new dynamic name.
		return NetPhoneLine{Text: host + " isn't found. Check the spelling, and that the name is turned on in your router. " +
			"If it is, check that this computer is on the internet.", Tone: "unsure"}
	}
	var out []string
	var four, six []netip.Addr
	for _, a := range at {
		a = a.Unmap().WithZone("")
		switch {
		case !a.IsGlobalUnicast() || a.IsPrivate() || cgnat.Contains(a):
		case a.Is4():
			four = append(four, a)
		default:
			six = append(six, a)
		}
		if s := a.String(); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	leads := host + " leads to " + wordsAnd(out)
	switch {
	case len(four)+len(six) == 0:
		return NetPhoneLine{Text: leads + ". Nobody outside your home can reach that.", Tone: "bad"}
	case wan.Kind == WANPublic && slices.Contains(four, wan.Addr):
		return NetPhoneLine{Text: host + " leads to " + wan.Addr.String() + ", the address " + strings.TrimSuffix(shows, " ") + ".", Tone: "good"}
	case wan.Kind == WANPublic:
		return NetPhoneLine{Text: leads + ", but " + shows + wan.Addr.String() + "." + on, Tone: "unsure"}
	case wan.Kind == WANPrivate:
		return NetPhoneLine{Text: leads + ". Check that the outer router, the one your router is behind, shows that address for the internet.", Tone: "unsure"}
	case wan.Kind == WANIPv6 && slices.Contains(six, wan.Addr):
		return NetPhoneLine{Text: host + " leads to " + wan.Addr.String() + ", the address " + strings.TrimSuffix(shows, " ") + ". Only networks with IPv6 reach it.", Tone: "unsure"}
	case wan.Dead():
		return NetPhoneLine{Text: leads + ", but " + shows + wan.Addr.String() + ", and a port forward can't work with that.", Tone: "unsure"}
	case len(four) == 0:
		return NetPhoneLine{Text: leads + ", which is IPv6 only. Many networks away from home can't reach it.", Tone: "unsure"}
	}
	return NetPhoneLine{Text: leads + ".", Tone: "good"}
}

// lanRouter is the address at home of the router that at, this computer's, is
// behind, "" when it isn't known.
func lanRouter(nets []lanNet, at string) string {
	for _, n := range nets {
		if n.Addr.String() != at {
			continue
		}
		// The key is the prefix, and then what lanGateway gave: the router's
		// address first.
		if f := strings.Fields(n.Key); len(f) > 1 {
			if gw, err := netip.ParseAddr(f[1]); err == nil {
				return gw.String()
			}
		}
	}
	return ""
}

// HomeName reports whether typed can be a home's name on the internet, or its
// address.
func HomeName(typed string) bool { return HomeHost(typed) != "" }

// HomeHost is the name or address that typed says, as others look it up: an
// address without its brackets, and a name with other letters than a to z, as å,
// in the form that stands for it on the internet (xn--…). It is "" when typed
// can't be either.
func HomeHost(typed string) string {
	host := strings.TrimSpace(typed)
	if in, ok := strings.CutPrefix(host, "["); ok {
		in, ok = strings.CutSuffix(in, "]")
		if a, err := netip.ParseAddr(in); !ok || err != nil || !a.Is6() {
			return ""
		}
		host = in
	}
	if _, err := netip.ParseAddr(host); err == nil {
		if network.CheckHubHost(host) != nil {
			return ""
		}
		return host
	}
	if strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) || strings.Contains(strings.ToLower(host), "xn--") {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return ""
		}
		host = ascii
	}
	if !canLookUp(host) {
		return ""
	}
	return host
}

// homeShown is host as its user knows it: with the letters that xn--… stands for.
func homeShown(host string) string {
	if s, err := idna.Display.ToUnicode(host); err == nil {
		return s
	}
	return host
}
