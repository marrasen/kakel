package e2e_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
	"golang.org/x/net/dns/dnsmessage"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/clientbuild"
	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/internal/webtest"
	"github.com/marrasen/kakel/network"
)

// TestPhones is the goal of the milestone "Phones on your network"
// (#406, review/phones-plan.md): T3 Code on the phone, at home or on
// mobile data, through kakel's two network relays, Home and picard.
//
// It runs on TestYourNetwork's harness: real binaries, each kakel on its
// own private X server. Two network relays run with -wireguard-listen
// on 127.0.0.1 and a UDP port the test picks once for each, so a relay
// started again keeps the port the phone's config names; a laptop (the
// admin), a desktop, and a kakel -serve called nas. A small HTTP and
// WebSocket server stands in for T3 Code on the desktop and on nas, and a test sshd (internal/sshtest) for
// nas's sshd. Each service keeps its own port, as T3 Code keeps 3773
// (#405's phone check): the phone reaches it at 10.98.99.x and the port
// the kakel offers it on.
//
// The phone is e2e/wgphone: a WireGuard client in user space, fed the
// exact text each QR code holds, as the kakel's /state says it. Its
// HTTP, WebSocket and SSH clients go through the tunnel.
//
// The test runs the steps in order. A step that can't run a part of what
// it checks notes it with waitsFor, and the test ends by skipping, saying
// which parts those are.
//
// Two parts run an older kakel, built from main at 8e5e048f, the last
// before phones: as nas, and as a second admin. They are left out, and
// the test ends by saying so, where git can't reach that commit.
// The day of "Done when" comes first, then the failure cases, and
// removing the phone last, as the cases need it.
//
// It runs only when KAKEL_E2E_NETWORK is set.
func TestPhones(t *testing.T) {
	if os.Getenv("KAKEL_E2E_NETWORK") == "" {
		t.Skip("the phones goal: set KAKEL_E2E_NETWORK=1 to run it")
	}
	// The day's world starts in step 1, once a relay can run WireGuard.
	p := &phones{day: &day{t: t, skip: map[int]bool{}, wireGuard: true}}
	steps := []phoneStep{
		// The day, as "Done when" has it.
		{1, "Home's and picard's relays run WireGuard on 127.0.0.1", p.relaysRunWireGuard},
		{2, "the laptop's network, with the desktop and nas in it, both relays, and T3 Code and SSH offered", p.network},
		{3, "no code while Home's address is private; Relays › Add to the network puts both relays' WireGuard keys in the roster, before any address", p.relaysInRoster},
		{4, "What your phones can open: T3 Code on desktop and SSH on nas ticked for picard, T3 Code on nas Home only, each at its own port", p.addresses},
		{5, "Add a phone: code 1 for Home, the tick, code 2 for picard, code 3 the start page", p.addPhone},
		{6, "the start page through Home lists the three services, green, with only the fix-a-link box's script", p.startPage},
		{7, "the start page's fix-a-link box opens a pairing link at the service's 10.98.99.x address", p.fixALink},
		{8, "T3 Code on desktop through Home: the page, and a WebSocket kept open", p.t3ThroughHome},
		{9, "SSH on nas through Home, and through picard: a shell from its sshd", p.sshThroughHome},
		{10, "Home stopped: through picard the same address answers; T3 Code on nas says picard doesn't carry it", p.homeStopped},
		{11, "nas stopped: its offline page on T3 Code's port, a reset on SSH's, within a second", p.nasAway},
		{12, "status: pixel's row says through which relay and when its last handshake was", p.status},
		// The failure cases.
		{13, "a wrong public name for Home, corrected: refused while private or without an address, then in the next code", p.wrongHome},
		{14, "Home answers from outside but not from this Wi-Fi: the page says to use picard here", p.noHairpin},
		{15, "Home answers from nowhere: the page says mobile data won't get in either", p.noOutside},
		{16, "not carried here: through picard, T3 Code on nas gets its page, other ports a reset, a forged knock refused", p.notCarried},
		{17, "unmapped: an address, a port on a mapped address, and 443: each a reset", p.unmapped},
		{18, "Home killed and started again: the same config handshakes and reaches T3 Code", p.relayRestart},
		{19, "a second phone and a map change leave the first phone's WebSocket up", p.othersUntouched},
		{20, "Everything off on nas: its page, and a line in nas's log", p.everythingOff},
		{21, "an older kakel is never knocked: the \"too old\" page", p.olderKakel},
		{22, "Give it a new key: the old config is dead on both relays, the new one works, addresses kept", p.newKey},
		{23, "names on: t3.desktop.kakel resolves through either relay, example.com resolves, nope.kakel doesn't", p.namesOn},
		{24, "Remove: the open WebSocket ends within 5 s, and neither relay takes a handshake again", p.remove},
		{25, "an older admin kakel removes nas: its addresses go grey on the laptop, and Delete clears them", p.olderAdmin},
	}
	var waiting []string
	for _, s := range steps {
		p.n = s.n
		start := time.Now()
		t.Logf("step %d: %s", s.n, s.what)
		s.do()
		t.Logf("step %d: done in %v", s.n, time.Since(start).Round(time.Millisecond))
	}
	for _, w := range p.parts {
		t.Logf("a part of step %d waits for %s: %s", w.n, w.issue, w.what)
		waiting = append(waiting, fmt.Sprintf("part of step %d (%s)", w.n, w.issue))
	}
	if len(waiting) > 0 {
		t.Skipf("every step built passed; these wait: %s", strings.Join(waiting, ", "))
	}
}

// phonePart is a part of a step that waits for an issue still to land.
type phonePart struct {
	n           int
	issue, what string
}

// waitsFor notes a part of this step that waits for issue, said at the
// end of the test.
func (p *phones) waitsFor(issue, what string) {
	p.parts = append(p.parts, phonePart{p.n, issue, what})
}

// phoneStep is one step of TestPhones: its number, what it checks, and
// its helper.
type phoneStep struct {
	n    int
	what string
	do   func()
}

// The public names of Home's and picard's WireGuard: a build for the
// tests tries them at 127.0.0.1 (relay.E2ENames), and no real name ends
// so.
const (
	homeHost   = "home.phones.test"
	home2Host  = "home2.phones.test"
	picardHost = "picard.phones.test"
)

// The names the plan gives.
const (
	// phoneName is what the laptop calls the phone.
	phoneName = "pixel"
	// sshName is the name nas offers its sshd under.
	sshName = "SSH"
	// startPage is where the relay's start page is, in the tunnel.
	startPage = "http://10.98.99.1/"
)

// startDNS is the relay's name server in the tunnel, as a code with names
// on says it.
var startDNS = netip.MustParseAddr("10.98.99.1")

// phones is the phones' day: TestYourNetwork's day, with what the phone
// steps leave for the next.
type phones struct {
	*day
	// homeWG and picardWG are where each relay's WireGuard listens, as
	// it printed it: the port the test gave it.
	homeWG, picardWG string
	// t3Desk and t3Nas stand in for T3 Code on the desktop and on nas,
	// and sshd for nas's sshd.
	t3Desk, t3Nas *standIn
	sshd          *sshtest.Server
	// deskID and nasID are the desktop's and nas's device IDs.
	deskID, nasID string
	// homeConf and picardConf are the exact text of codes 1 and 2.
	homeConf, picardConf string
	// phone is pixel with its Home tunnel on, held open across steps,
	// from its latest code (steps 22 and 23 replace it), and ws a
	// WebSocket it keeps open to T3 Code on desktop. ws dies when Home
	// stops (step 10): steps 19 and 24 open a fresh one.
	phone *wgphone.Phone
	ws    *websocket.Conn
	// oldConfs and oldAddrs are pixel's codes and the address map as they
	// were before step 22 gave it a new key.
	oldConfs []string
	oldAddrs []netPhoneAddr
	// tablet is a phone added in step 23, its Home tunnel on until the
	// end: nothing removes it.
	tablet *wgphone.Phone
	// older is kakel as it was before phones, "" until olderExe built it.
	older string
	// parts are the parts of steps that wait for an issue (waitsFor).
	parts []phonePart
}

// await waits until why says nothing is wrong, and else stops the test.
func (p *phones) await(what string, within time.Duration, why func() string) {
	p.t.Helper()
	last, began := "", time.Now()
	for end := time.Now().Add(within); ; time.Sleep(200 * time.Millisecond) {
		if last = why(); last == "" {
			saySlow(p.t, began, what)
			return
		}
		if time.Now().After(end) {
			p.t.Fatalf("step %d: waited %v for %s: %s", p.n, within, what, last)
		}
	}
}

// Step 1: both relays run WireGuard (#409), as "Done when" step 1 has
// them, on 127.0.0.1 and a UDP port the test picked for each. Each
// prints where its WireGuard listens.
func (p *phones) relaysRunWireGuard() {
	p.t.Helper()
	p.w, p.lan = newWorld(p.t), privateAddr()
	if end, ok := p.t.Deadline(); ok && time.Until(end) < 25*time.Minute {
		p.t.Fatal("the phones goal waits up to 2 minutes a step: run it with -timeout 30m")
	}
	if !p.takes("wireguard-listen", "-relay") {
		p.notBuilt("#409", "kakel -relay takes no -wireguard-listen")
	}
	p.startRelay()
	p.homeWG = p.wireGuardOf(p.relay)
}

// wireGuardOf is where relay r's WireGuard listens: 127.0.0.1 and the
// port the test gave it, once the relay has said so. The relay must log
// the port it bound, not the one it was asked for: a line naming
// WireGuard and 127.0.0.1:0 is refused.
func (p *phones) wireGuardOf(r *netRelay) string {
	p.t.Helper()
	if r.wgPort == 0 {
		p.t.Fatalf("step %d: the relay at %s runs no WireGuard", p.n, r.addr)
	}
	want := strconv.Itoa(r.wgPort)
	at := regexp.MustCompile(`(?i)wireguard[^\n]*?127\.0\.0\.1:(\d+)`)
	p.await("the relay to say its WireGuard listens at 127.0.0.1:"+want+" (#409)", 30*time.Second, func() string {
		var said []string
		for _, m := range at.FindAllStringSubmatch(r.log.String(), -1) {
			if m[1] == want {
				return ""
			}
			said = append(said, m[1])
		}
		if slices.Contains(said, "0") {
			return "it logged port 0, not the port it bound"
		}
		return fmt.Sprintf("no line naming WireGuard and 127.0.0.1:%s (ports said: %v)", want, said)
	})
	return "127.0.0.1:" + want
}

// Step 2: the network of TestYourNetwork's steps 2 to 4 and 13, built
// with what is there today: the laptop creates it, the desktop and nas
// join, picard is added. nas starts again offering T3 Code and SSH with
// -offer-port; the desktop offers T3 Code in Settings › Network › Ports
// this kakel offers, with Everything on.
func (p *phones) network() {
	p.t.Helper()
	p.createOnLaptop()
	p.enrolDesktop()
	p.enrolServer()
	p.addPicard()
	p.picardWG = p.wireGuardOf(p.picard)
	for _, dev := range p.desktop.state().Network.Devices {
		if dev.This {
			p.deskID = dev.ID
		}
	}
	for _, dev := range p.server.state().Network.Devices {
		if dev.This {
			p.nasID = dev.ID
		}
	}

	p.t3Desk, p.t3Nas = newStandIn(p.t, "desktop"), newStandIn(p.t, "nas")
	p.sshd = sshtest.New(p.t)
	p.server.stop()
	p.server = p.w.startServer("nas's kakel", p.serverHome,
		"-offer-port", portName+"="+p.t3Nas.addr, "-offer-port", sshName+"="+p.sshd.Addr())
	p.joined(p.server, 3)

	k := p.desktop
	np := p.networkPane(k, p.dw)
	p.typeInto(k, np, "#358", "the port's name", starting("text field", "Name, as T3 Code"), portName)
	p.typeInto(k, np, "#358", "the port's address", starting("text field", "Address, as 127.0.0.1"), p.t3Desk.addr)
	p.click(k, np, "#358", "Share", named("button", "Share"))
	if k.shows(np, named("button", "Turn Everything on"), 5*time.Second) {
		k.click(np, "Turn Everything on", named("button", "Turn Everything on"))
	}
	p.await("the laptop to see T3 Code on both, and SSH on nas", longest, func() string {
		var got []string
		for _, port := range p.laptop.state().Network.Ports {
			got = append(got, port.Kakel+" "+port.Name)
		}
		for _, want := range []string{p.deskID + " " + portName, p.nasID + " " + portName, p.nasID + " " + sshName} {
			if !slices.Contains(got, want) {
				return fmt.Sprintf("ports %q, no %q", got, want)
			}
		}
		return ""
	})
}

// Step 3: Settings › Network › Relays shows "runs WireGuard · not in the
// network yet" on Home and picard; Add to the network (asks to unlock)
// writes each relay's WireGuard key, port and host into the roster in a
// version of its own, before any address or phone (#413).
func (p *phones) relaysInRoster() {
	p.t.Helper()
	l := p.laptop
	p.privateHome()
	np := p.networkPane(l, p.lw)
	// Before any phone or address, one version for each relay.
	for i, host := range []string{homeHost, picardHost} {
		p.await("the laptop to see that both relays run WireGuard", longest, func() string {
			for _, rl := range l.state().Network.Relays[i:] {
				if rl.WireGuard != "waits" {
					return fmt.Sprintf("%s: %q", rl.Address, rl.WireGuard)
				}
			}
			return ""
		})
		before := l.state().Network.Roster
		p.needs(l, np, "#413", "what picard's row says", func(n node) bool {
			return strings.Contains(n.Name, "runs WireGuard · not in the network yet")
		})
		p.click(l, np, "#413", "Add to the network", named("button", "Add to the network"))
		// The tests' relays are at localhost, which no phone reaches: a
		// public name is asked for.
		ask, ok := l.anyShows(named("text field", "Public name or address"), 30*time.Second)
		if !ok {
			p.t.Fatalf("step %d: no question for %s's public name", p.n, host)
		}
		p.typeInto(l, ask, "#413", "the public name", named("text field", "Public name or address"), host)
		l.key(ask, "enter")
		p.vaultIfAsked(l)
		p.await("a roster version with "+host+"'s WireGuard key", longest, func() string {
			n := l.state().Network
			if n.Roster != before+1 || n.Relays[i].WireGuard != "in" || len(n.Phones) != 0 || len(n.PhoneAddrs) != 0 {
				return fmt.Sprintf("version %d, from %d, %+v", n.Roster, before, n.Relays)
			}
			return ""
		})
	}
}

// privateHome opens Add a phone while the network holds no public name
// for Home, whose own address is a private one, and then Tailscale's: no
// code until a public one is given, and a private name is refused.
// Nothing is signed.
func (p *phones) privateHome() {
	p.t.Helper()
	l := p.laptop
	before := l.state().Network.Roster
	for _, host := range []string{"192.168.1.10", "100.101.102.103"} {
		p.hook(l, map[string]string{"op": "home-at", "name": host}, nil)
		np := p.openAddPhone()
		p.says(np, host+", is private")
		p.needs(l, np, "#413", "Show the code turned off", func(n node) bool {
			return n.Role == "button" && n.Name == "Show the code" && n.Disabled
		})
		p.typeInto(l, np, "#413", "Home's public name", starting("text field", "Public name or address"), "nas.lan")
		p.click(l, np, "#413", "Use it", named("button", "Use it"))
		p.says(np, "nas.lan is a private name or address too")
		p.closeAddPhone(np, "Cancel")
	}
	p.hook(l, map[string]string{"op": "home-at"}, nil)
	if n := l.state().Network; n.Code != "" || n.Roster != before {
		p.t.Fatalf("step %d: with Home at a private address, a code shows, or version %d became %d", p.n, before, n.Roster)
	}
}

// hook posts do to POST /phones on k (app/e2ephones.go), and reads its
// answer into out.
func (p *phones) hook(k *kakel, do, out any) {
	p.t.Helper()
	if err := k.call("POST", "/phones", do, out); err != nil {
		p.t.Fatalf("step %d: POST /phones %+v: %v", p.n, do, err)
	}
}

// relayNames are what the laptop's /state calls Home and picard.
func (p *phones) relayNames() (home, picard string) {
	p.t.Helper()
	rls := p.laptop.state().Network.Relays
	if len(rls) != 2 {
		p.t.Fatalf("step %d: relays %+v", p.n, rls)
	}
	return rls[0].Name, rls[1].Name
}

// Step 4: Phone addresses › Add an address… on the laptop (#414). T3
// Code on desktop, carried by Home only at first ("New addresses are
// carried by Home"), then picard ticked beside its warning; T3 Code on
// nas, left at Home only, once an address that is taken was refused; SSH
// on nas, picard ticked in the form. Each keeps the port its kakel
// offers it on: 10.98.99.x:<that port>.
func (p *phones) addresses() {
	p.t.Helper()
	l := p.laptop
	home, picard := p.relayNames()
	before := l.state().Network.Roster
	np := p.networkPane(l, p.lw)
	p.says(np, "Phones open new programs through "+home+".")

	desk := "10.98.99.2:" + p.t3Desk.port
	p.pickPort(np, "desktop", portName, desk)
	p.addIt(np, p.deskID, portName, desk)
	if via := p.addrOf(p.deskID, portName).Via; !slices.Equal(via, []string{home}) {
		p.t.Fatalf("step %d: a new address is carried by %v, not %s", p.n, via, home)
	}
	p.carry(np, picard, portName+" on desktop", "think twice for "+portName)
	p.await("picard to carry T3 Code on desktop", longest, func() string {
		if a := p.addrOf(p.deskID, portName); !slices.Equal(a.Via, []string{home, picard}) {
			return fmt.Sprintf("carried by %v", a.Via)
		}
		return ""
	})

	nas := "10.98.99.3:" + p.t3Nas.port
	p.pickPort(np, "server", portName, nas)
	v := l.state().Network.Roster
	p.typeAddr(np, desk)
	p.click(l, np, "#414", "Add", named("button", "Add"))
	p.says(np, "is taken: "+portName+" on desktop has it")
	if n := l.state().Network; n.Roster != v || len(n.PhoneAddrs) != 1 {
		p.t.Fatalf("step %d: a taken address made version %d of %d: %+v", p.n, n.Roster, v, n.PhoneAddrs)
	}
	p.typeAddr(np, nas)
	p.addIt(np, p.nasID, portName, nas)

	shell := "10.98.99.3:" + portOf(p.sshd.Addr())
	p.pickPort(np, "server", sshName, shell)
	// The tests' sshd is at a port of its own, not 22, so kakel can't know
	// that it is SSH, and warns as of any port.
	p.carry(np, picard, sshName, "think twice for "+sshName)
	p.addIt(np, p.nasID, sshName, shell)

	for _, want := range []struct {
		kakel, port string
		via         []string
	}{
		{p.deskID, portName, []string{home, picard}},
		{p.nasID, portName, []string{home}},
		{p.nasID, sshName, []string{home, picard}},
	} {
		if a := p.addrOf(want.kakel, want.port); !slices.Equal(a.Via, want.via) {
			p.t.Fatalf("step %d: %s on %s is carried by %v, not %v", p.n, want.port, want.kakel, a.Via, want.via)
		}
	}
	// Three addresses and one relay ticked: a version each, and no more.
	if v := l.state().Network.Roster; v != before+4 {
		p.t.Fatalf("step %d: four changes took version %d to %d", p.n, before, v)
	}
}

// pickPort opens Add an address… and picks the port of the kakel there,
// which fills in the address at.
func (p *phones) pickPort(np, kakel, port, at string) {
	p.t.Helper()
	l := p.laptop
	p.click(l, np, "#414", "Add a program…", func(n node) bool { return named("button", "Add a program…")(n) && !n.Disabled })
	p.choose(np, "Kakel", kakel)
	p.choose(np, "Port", port+" · ")
	l.find(np, "the address "+at+" filled in", func(n node) bool { return n.shown() && n.Role == "text field" && n.Value == at })
}

// choose picks the choice that starts with want in the drop-down label.
func (p *phones) choose(np, label, want string) {
	p.t.Helper()
	l := p.laptop
	p.click(l, np, "#414", "the drop-down "+label, named("combo box", label))
	p.click(l, np, "#414", want, starting("menu item", want))
	l.find(np, want+" picked", func(n node) bool { return named("combo box", label)(n) && strings.HasPrefix(n.Value, want) })
}

// typeAddr types at in the form's address field, in place of what it
// says.
func (p *phones) typeAddr(np, at string) {
	p.t.Helper()
	l := p.laptop
	field := starting("text field", "Address and port, as")
	p.click(l, np, "#414", "the address", field)
	l.key(np, "ctrl+a")
	l.typeIn(np, at)
	l.find(np, "the address typed", func(n node) bool { return field(n) && n.Value == at })
}

// addIt clicks Add in the form, unlocks the secrets if they are locked,
// and waits for port on the kakel id at the address at, and for the form
// to fold away.
func (p *phones) addIt(np, id, port, at string) {
	p.t.Helper()
	l := p.laptop
	p.click(l, np, "#414", "Add", func(n node) bool { return named("button", "Add")(n) && !n.Disabled })
	p.vaultIfAsked(l)
	p.await(port+" at "+at, longest, func() string {
		m := l.state().Network.PhoneAddrs
		if !slices.ContainsFunc(m, func(a netPhoneAddr) bool { return a.Kakel == id && a.Port == port && a.Addr == at }) {
			return fmt.Sprintf("addresses %+v", m)
		}
		if l.shows(np, starting("text field", "Address and port, as"), 0) {
			return "the form is still open"
		}
		return ""
	})
}

// carry ticks relay for what, as its button says it, reads its warning,
// which says warns, and allows it.
func (p *phones) carry(np, relay, what, warns string) {
	p.t.Helper()
	l := p.laptop
	p.click(l, np, "#414", relay+" for "+what, func(n node) bool {
		return named("button", relay)(n) && !n.Disabled && strings.Contains(n.Desc, "doesn't carry "+what+":")
	})
	p.says(np, warns)
	p.click(l, np, "#414", "Allow", named("button", "Allow"))
	l.find(np, relay+" ticked for "+what, func(n node) bool {
		return named("button", relay)(n) && strings.Contains(n.Desc, " carries "+what+":")
	})
}

// deleteAddr deletes the address at with its ⋯ menu, and waits for it to
// be gone from the map and the page.
func (p *phones) deleteAddr(np, at string) {
	p.t.Helper()
	l := p.laptop
	more := starting("button", "More for "+at+",")
	p.click(l, np, "#414", "⋯ of "+at, func(n node) bool { return more(n) && !n.Disabled })
	p.click(l, np, "#414", "Delete", named("menu item", "Delete"))
	p.vaultIfAsked(l)
	p.await(at+" deleted", longest, func() string {
		if m := l.state().Network.PhoneAddrs; slices.ContainsFunc(m, func(a netPhoneAddr) bool { return a.Addr == at }) {
			return fmt.Sprintf("addresses %+v", m)
		}
		if l.shows(np, more, 0) {
			return "its row is still there"
		}
		return ""
	})
}

// addrOf is the map entry for the port name on the kakel id, as the
// laptop's /state says it.
func (p *phones) addrOf(id, name string) netPhoneAddr {
	p.t.Helper()
	m := p.laptop.state().Network.PhoneAddrs
	for _, a := range m {
		if a.Kakel == id && a.Port == name {
			return a
		}
	}
	p.t.Fatalf("step %d: no address for %s on %s in %+v", p.n, name, id, m)
	return netPhoneAddr{}
}

// Step 5: Add a phone…, named pixel (#413). The page tests both relays
// and shows code 1 for Home. The phone turns the tunnel on with its
// exact text: the page ticks "pixel reached Home" and slides to code 2
// by itself; picard's too; code 3 is http://10.98.99.1. The phone keeps
// its Home tunnel on for the steps after.
func (p *phones) addPhone() {
	p.t.Helper()
	l := p.laptop
	home, picard := p.relayNames()
	np := p.openAddPhone()
	for _, want := range []string{
		starts(home) + " answers on UDP " + portOf(p.homeWG) + " from outside (" + picard + " tried it)",
		starts(home) + " also answers from this Wi-Fi",
		starts(picard) + " answers on UDP " + portOf(p.picardWG) + " from outside (" + home + " tried it)",
		starts(picard) + " also answers from this Wi-Fi",
	} {
		p.says(np, want)
	}
	if code := l.state().Network.Code; code != "" {
		p.t.Fatalf("step %d: a code before the phone has a name", p.n)
	}
	// "phone" is filled in and selected: typing takes its place.
	p.nameIt(np, phoneName)
	p.homeConf = p.code(p.homeWG, "")
	p.needs(l, np, "#413", "the tunnel's name", func(n node) bool {
		return strings.Contains(n.Name, network.TunnelName(home))
	})
	slid := func(ph *wgphone.Phone, to string, there func(code string) bool) {
		p.t.Helper()
		start := time.Now()
		p.await("the page to slide on to "+to, 10*time.Second, func() string {
			if !there(l.state().Network.Code) {
				return "it shows the code before"
			}
			return ""
		})
		// Two seconds, as the plan has it, and one for the test to look.
		if took := time.Since(start); took > 3*time.Second {
			p.t.Fatalf("step %d: the page went on %v after the handshake", p.n, took)
		}
	}
	p.phone = p.up(p.homeConf)
	slid(p.phone, "picard's code", func(code string) bool {
		c, err := wgphone.Parse(code)
		return err == nil && portOf(c.Endpoint) == portOf(p.picardWG)
	})
	p.picardConf = p.code(p.picardWG, p.homeConf)
	p.says(np, "Whoever controls "+picard+" could open the same")
	p.says(np, sshName+" on server")
	ph := p.up(p.picardConf)
	slid(ph, "the start page's link", func(code string) bool { return code+"/" == startPage })
	ph.Close()
	p.click(l, np, "#413", "Done", named("button", "Done"))
	p.needs(l, np, "#413", "pixel in the list of phones", func(n node) bool { return n.shown() && n.Name == phoneName })
	if code := l.state().Network.Code; code != "" {
		p.t.Fatalf("step %d: a code is still there after Done", p.n)
	}
	p.keyNowhere(p.homeConf)
	// Every kakel takes the roster with pixel before it is asked for a
	// stream: a kakel behind refuses it, as its check 1 says.
	want := p.laptop.state().Network.Roster
	for _, k := range []*kakel{p.desktop, p.server} {
		p.await("the desktop and nas to take the roster with pixel", longest, func() string {
			if v := k.state().Network.Roster; v < want {
				return fmt.Sprintf("version %d, not %d", v, want)
			}
			return ""
		})
	}
	p.phone.Close()
	p.phone = p.up(p.homeConf)
	// pixel's own Home tunnel again: picard's took its place.
	p.await("the phone's Home tunnel again", longest, func() string {
		r, err := p.phone.HTTP(5 * time.Second).Get(startPage)
		if err != nil {
			return err.Error()
		}
		_ = r.Body.Close()
		return ""
	})
}

// openAddPhone opens Add a phone… on the laptop, its secrets unlocked,
// and is the window it shows in.
func (p *phones) openAddPhone() string {
	p.t.Helper()
	l := p.laptop
	np := p.networkPane(l, p.lw)
	p.click(l, np, "#413", "Add a phone…", named("button", "Add a phone…"))
	p.vaultIfAsked(l)
	nameField := func(n node) bool { return n.shown() && n.Role == "text field" && n.Value == "phone" }
	// The first step asks which computers the phone may use (#601). These
	// steps are of a phone for programs alone: None. With no phone address
	// yet, Other programs asks what the phone is for (#468); these steps
	// give the addresses on their own, so nothing is picked there.
	p.needs(l, np, "#601", "the step Computers", func(n node) bool { return n.shown() && n.Name == "Which computers may this phone use?" })
	p.click(l, np, "#601", "None", named("radio button", "None"))
	p.click(l, np, "#601", "Next", func(n node) bool { return named("button", "Next")(n) && !n.Disabled })
	p.needs(l, np, "#413", "the phone's name", nameField)
	return np
}

// nameIt types name in place of the one filled in, and clicks Show the
// code.
func (p *phones) nameIt(np, name string) {
	p.t.Helper()
	l := p.laptop
	l.typeIn(np, name)
	l.find(np, "the phone's name filled in", func(n node) bool { return n.Role == "text field" && n.Value == name })
	p.showCode(np)
}

// showCode clicks Show the code, once it may be.
func (p *phones) showCode(np string) {
	p.t.Helper()
	before := p.laptop.state().Network.Code
	p.click(p.laptop, np, "#413", "Show the code", func(n node) bool {
		return n.shown() && n.Role == "button" && n.Name == "Show the code" && !n.Disabled
	})
	p.vaultIfAsked(p.laptop, func() bool {
		code := p.laptop.state().Network.Code
		return code != "" && code != before
	})
}

// closeAddPhone closes Add a phone with the button called button.
func (p *phones) closeAddPhone(np, button string) {
	p.t.Helper()
	p.click(p.laptop, np, "#413", button, named("button", button))
	p.needs(p.laptop, np, "#413", "the phones again", named("button", "Add a phone…"))
}

// starts is a relay's name as it starts a sentence.
func starts(name string) string { return strings.ToUpper(name[:1]) + name[1:] }

// says waits for window np of the laptop to say text, on one line.
func (p *phones) says(np, text string) {
	p.t.Helper()
	p.await("the page to say "+strconv.Quote(text), longest, func() string {
		nodes, err := p.laptop.read(np)
		if err != nil {
			return err.Error()
		}
		for _, n := range nodes {
			if strings.Contains(n.Name, text) {
				return ""
			}
		}
		return "it shows:\n" + said(nodes)
	})
}

// keyNowhere wants the private key in conf in no file of the laptop's
// home and no line of its log: it is sealed in the secrets alone.
func (p *phones) keyNowhere(conf string) {
	p.t.Helper()
	m := regexp.MustCompile(`PrivateKey = (\S+)`).FindStringSubmatch(conf)
	if m == nil {
		p.t.Fatalf("step %d: the code has no PrivateKey", p.n)
	}
	raw, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		p.t.Fatal(err)
	}
	holds := func(b []byte) bool {
		return bytes.Contains(b, []byte(m[1])) || bytes.Contains(b, raw) || bytes.Contains(bytes.ToLower(b), []byte(hex.EncodeToString(raw)))
	}
	files := 0
	_ = filepath.WalkDir(p.laptopHome, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		files++
		if holds(b) {
			p.t.Errorf("step %d: %s holds the phone's key", p.n, path)
		}
		return nil
	})
	if files == 0 {
		p.t.Fatalf("step %d: no file in the laptop's home %s", p.n, p.laptopHome)
	}
	if holds([]byte(p.laptop.log.String())) {
		p.t.Fatalf("step %d: the laptop's log says the phone's key", p.n)
	}
}

// code waits for the add page to show a code for the relay whose
// WireGuard is at endpoint, other than old, and is its exact text.
func (p *phones) code(endpoint, old string) string {
	p.t.Helper()
	var text string
	p.await("a code for "+endpoint, longest, func() string {
		text = p.laptop.state().Network.Code
		if old != "" && text == old {
			return "the code is the one before"
		}
		c, err := wgphone.Parse(text)
		if err != nil {
			return fmt.Sprintf("the code %q: %v", text, err)
		}
		if _, port, _ := net.SplitHostPort(c.Endpoint); port != portOf(endpoint) {
			return "the code is for " + c.Endpoint
		}
		return ""
	})
	return text
}

// atHome is conf with the tests' public names of the relays as the
// phone looks them up: 127.0.0.1.
func atHome(conf string) string {
	return strings.NewReplacer(homeHost, "127.0.0.1", home2Host, "127.0.0.1", picardHost, "127.0.0.1").Replace(conf)
}

// up turns a tunnel on from conf and waits for its handshake.
func (p *phones) up(conf string) *wgphone.Phone {
	p.t.Helper()
	ph, err := wgphone.Up(atHome(conf))
	if err != nil {
		p.t.Fatalf("step %d: the phone can't read its code: %v", p.n, err)
	}
	p.t.Cleanup(ph.Close)
	if err := ph.AwaitHandshake(10 * time.Second); err != nil {
		p.t.Fatalf("step %d: %v", p.n, err)
	}
	return ph
}

// Step 6: the start page at http://10.98.99.1 through Home (#412): one
// row per service with its address and port, a green dot each, "You're
// in through" with the relay's host, and one script only: the
// fix-a-link box's, allowed by its hash and nothing else (the user's
// choice after #405's phone checks).
func (p *phones) startPage() {
	p.t.Helper()
	r, err := p.phone.HTTP(10 * time.Second).Get(startPage)
	if err != nil {
		p.t.Fatalf("step %d: the start page: %v", p.n, err)
	}
	policy := r.Header.Get("Content-Security-Policy")
	_ = r.Body.Close()
	page := p.get(p.phone, startPage, http.StatusOK)
	sshHost, sshPort, _ := net.SplitHostPort(p.addrOf(p.nasID, sshName).Addr)
	for _, want := range []string{"You're in through " + p.called(p.relay), p.addrOf(p.deskID, portName).Addr,
		p.addrOf(p.nasID, portName).Addr, "ssh user@" + sshHost + " -p " + sshPort} {
		if !strings.Contains(page, want) {
			p.t.Fatalf("step %d: the start page lacks %q:\n%s", p.n, want, page)
		}
	}
	if n := strings.Count(strings.ToLower(page), "<script"); n != 1 || strings.Contains(strings.ToLower(page), "<script src") ||
		!strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "script-src 'sha256-") {
		p.t.Fatalf("step %d: the start page has %d scripts, its policy %q:\n%s", p.n, n, policy, page)
	}
	for _, a := range []string{p.addrOf(p.deskID, portName).Addr, p.addrOf(p.nasID, portName).Addr, p.addrOf(p.nasID, sshName).Addr} {
		if got := rowState(page, a); got != "on" {
			p.t.Fatalf("step %d: the start page's dot for %s is %q, not green:\n%s", p.n, a, got, page)
		}
	}
}

// called is what the pages call the relay r: after its host, never the
// network's name, which no relay may learn. The tests' relays share a
// host, so their ports are in it.
func (p *phones) called(r *netRelay) string {
	ro := network.Roster{Relays: []network.Relay{{Address: p.relay.addr}, {Address: p.picard.addr}}}
	if r == p.picard {
		return ro.RelayNames()[1]
	}
	return ro.RelayNames()[0]
}

// rowState is the state the start page gives the row for the address
// at, as its dot shows it: "on" (green), "away", "old" or "elsewhere";
// "" for no row.
func rowState(page, at string) string {
	ip, port, _ := net.SplitHostPort(at)
	m := regexp.MustCompile(`<li data-state="([a-z]+)" data-addr="` + regexp.QuoteMeta(ip) + `" data-port="` + port + `"`).FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return m[1]
}

// startStates waits until the start page through ph gives each address
// its state.
func (p *phones) startStates(ph *wgphone.Phone, what string, want map[string]string) {
	p.t.Helper()
	p.await(what, longest, func() string {
		r, err := ph.HTTP(5 * time.Second).Get(startPage)
		if err != nil {
			return err.Error()
		}
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		for at, state := range want {
			if got := rowState(string(b), at); got != state {
				return fmt.Sprintf("%s is %q, not %q", at, got, state)
			}
		}
		return ""
	})
}

// Step 7: the fix-a-link box on the start page (#412). T3 Code's pairing
// QR names the desktop's own address, as
// http://192.168.50.104:3773/pair#token=…. Pasted into the box, the
// page opens it with the host swapped for that service's 10.98.99.x
// address, matched by machine and port, the # part kept as it is. The
// page can't use a camera on plain http, so the box takes a paste only.
func (p *phones) fixALink() {
	p.t.Helper()
	proxy := newPhoneProxy(p.t, p.phone)
	b, err := webtest.Start("--proxy-server=http://"+proxy.addr, "--proxy-bypass-list=<-loopback>")
	if errors.Is(err, webtest.ErrNoChrome) {
		p.t.Logf("step %d: %v: the box is left untried here", p.n, err)
		return
	}
	if err != nil {
		p.t.Fatal(err)
	}
	defer b.Close()
	page := b.Open(p.t, startPage, 412, 915, 2, "")
	defer page.Close()
	page.Await("the start page with its fix-a-link box", `document.getElementById("fix-form") && !document.getElementById("fix-form").hidden`, longest)
	link := "http://192.168.50.104:" + p.t3Desk.port + "/pair#token=abc"
	page.Eval(`(function () { var i = document.getElementById("link"); i.value = "`+link+`";
		document.getElementById("fix-form").requestSubmit(); })()`, nil)
	want := "http://" + p.addrOf(p.deskID, portName).Addr + "/pair#token=abc"
	page.Await("the pairing link opened at "+want, `location.href === "`+want+`"`, 30*time.Second)
	for _, u := range proxy.asked() {
		if strings.Contains(u, "token") || strings.Contains(u, "192.168.50.104") {
			p.t.Fatalf("step %d: a request carried the pairing link: %s", p.n, u)
		}
	}
}

// phoneProxy is an HTTP proxy on 127.0.0.1 that sends every request
// through the phone's tunnel, so Chrome sees what the phone's browser
// sees. It keeps every URL it was asked for.
type phoneProxy struct {
	addr string
	mu   sync.Mutex
	seen []string
}

func newPhoneProxy(t *testing.T, ph *wgphone.Phone) *phoneProxy {
	t.Helper()
	p := &phoneProxy{}
	rp := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL = r.In.URL
			r.Out.Host = r.In.Host
		},
		Transport: &http.Transport{DialContext: ph.DialContext},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.addr = ln.Addr().String()
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.seen = append(p.seen, r.URL.String())
		p.mu.Unlock()
		if !r.URL.IsAbs() {
			http.Error(w, "plain http only", http.StatusBadRequest)
			return
		}
		rp.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return p
}

func (p *phoneProxy) asked() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.seen)
}

// Step 8: T3 Code on desktop through Home (#411): the page loads, and a
// WebSocket opened to it stays open for the steps after. picard carries
// it too: the page loads through picard's tunnel as well.
func (p *phones) t3ThroughHome() {
	p.t.Helper()
	a := p.addrOf(p.deskID, portName).Addr
	if page := p.get(p.phone, "http://"+a+"/", http.StatusOK); page != p.t3Desk.says() {
		p.t.Fatalf("step %d: T3 Code on desktop said %q", p.n, page)
	}
	picard := p.up(p.picardConf)
	if page := p.get(picard, "http://"+a+"/", http.StatusOK); page != p.t3Desk.says() {
		p.t.Fatalf("step %d: T3 Code on desktop through picard said %q", p.n, page)
	}
	picard.Close()
	p.ws = p.webSocket(p.phone, a)
	p.echo(p.ws)
}

// Step 9: SSH on nas through Home, and then picard: a shell from the test
// sshd, signed in end to end.
func (p *phones) sshThroughHome() {
	p.t.Helper()
	a := p.addrOf(p.nasID, sshName).Addr
	p.shell(p.phone, a)
	picard := p.up(p.picardConf)
	p.shell(picard, a)
	picard.Close()
}

// Step 10: Home's relay stopped (#412). The phone turns picard's tunnel
// on: T3 Code on desktop answers at the same address. T3 Code on nas,
// Home only, answers picard's "not carried here" page on its own port,
// which says to turn on the tunnel of Home's relay.
func (p *phones) homeStopped() {
	p.t.Helper()
	p.relay.stop()
	picard := p.up(p.picardConf)
	desk := p.addrOf(p.deskID, portName).Addr
	if page := p.get(picard, "http://"+desk+"/", http.StatusOK); page != p.t3Desk.says() {
		p.t.Fatalf("step %d: T3 Code on desktop through picard said %q", p.n, page)
	}
	page := p.get(picard, "http://"+p.addrOf(p.nasID, portName).Addr+"/", http.StatusServiceUnavailable)
	if !strings.Contains(page, "turn on "+network.TunnelName(p.called(p.relay))+".") {
		p.t.Fatalf("step %d: not carried by picard, T3 Code on nas said:\n%s", p.n, page)
	}
	picard.Close()
	p.relay.start()
	// Every kakel back on Home, and the phone's Home tunnel with them: the
	// start page through it has all three green again.
	p.startStates(p.phone, "every kakel back on Home, through the phone's Home tunnel", map[string]string{
		p.addrOf(p.deskID, portName).Addr: "on", p.addrOf(p.nasID, portName).Addr: "on", p.addrOf(p.nasID, sshName).Addr: "on",
	})
}

// Step 11: nas's kakel stopped (#412). Through Home, T3 Code on nas
// answers the offline page on its own port, "its kakel isn't on this
// relay now. Last seen …", and SSH on nas a reset, each within a second.
// nas starts again after.
func (p *phones) nasAway() {
	p.t.Helper()
	p.server.stop()
	t3, ssh := p.addrOf(p.nasID, portName).Addr, p.addrOf(p.nasID, sshName).Addr
	// First the relay knows nas is gone, as the laptop sees it; then only
	// the request is timed.
	p.await("the laptop to see nas gone", longest, func() string {
		for _, dev := range p.laptop.state().Network.Devices {
			if dev.ID == p.nasID && dev.Online {
				return "nas still online"
			}
		}
		return ""
	})
	start := time.Now()
	page := p.get(p.phone, "http://"+t3+"/", http.StatusServiceUnavailable)
	took := time.Since(start)
	if !strings.Contains(page, "isn't on this hub now") || took > time.Second {
		p.t.Fatalf("step %d: with nas away, T3 Code on nas said, in %v:\n%s", p.n, took, page)
	}
	p.reset(p.phone, ssh)
	p.nasBack()
}

// nasBack starts nas's kakel again with its offers, and waits for it on
// both relays, as the start page through each shows it.
func (p *phones) nasBack() {
	p.t.Helper()
	p.server = p.w.startServer("nas's kakel", p.serverHome,
		"-offer-port", portName+"="+p.t3Nas.addr, "-offer-port", sshName+"="+p.sshd.Addr())
	p.joined(p.server, 3)
	t3, ssh := p.addrOf(p.nasID, portName).Addr, p.addrOf(p.nasID, sshName).Addr
	p.startStates(p.phone, "nas back on Home", map[string]string{t3: "on", ssh: "on"})
	picard := p.up(p.picardConf)
	p.startStates(picard, "nas back on picard", map[string]string{t3: "elsewhere", ssh: "on"})
	picard.Close()
	// pixel's own Home tunnel again: picard's took its place.
	p.await("the phone's Home tunnel again", longest, func() string {
		r, err := p.phone.HTTP(5 * time.Second).Get(startPage)
		if err != nil {
			return err.Error()
		}
		_ = r.Body.Close()
		return ""
	})
}

// Step 12: on the laptop, pixel's row says "through Home · handshake
// 10 s ago", and /state says the same (#415).
func (p *phones) status() {
	p.t.Helper()
	p.await("pixel's handshake through Home", 15*time.Second, func() string {
		for _, ph := range p.laptop.state().Network.Phones {
			if ph.Name == phoneName && ph.Through == p.called(p.relay) && time.Since(ph.Handshake) < 3*time.Minute {
				return ""
			}
		}
		return fmt.Sprintf("phones %+v", p.laptop.state().Network.Phones)
	})
	np := p.networkPane(p.laptop, p.lw)
	p.says(np, "through "+p.called(p.relay)+" · handshake ")
	p.needs(p.laptop, np, "#415", "pixel's dot lit", func(n node) bool { return n.shown() && n.Name == "connected" })
}

// phoneMenu picks item from the ⋯ menu of the phone called name, on the
// laptop's Settings › Network, and is the window it shows in.
func (p *phones) phoneMenu(name, item string) string {
	p.t.Helper()
	l := p.laptop
	np := p.networkPane(l, p.lw)
	p.click(l, np, "#415", "⋯ of "+name, func(n node) bool { return named("button", "More for "+name)(n) && !n.Disabled })
	p.click(l, np, "#415", item, func(n node) bool { return named("menu item", item)(n) && !n.Disabled })
	return np
}

// answers clicks yes on the question titled title, in whichever of the
// laptop's windows asks it.
func (p *phones) answers(title, yes string) {
	p.t.Helper()
	isAsk := func(n node) bool { return n.shown() && n.Role == "dialog" && n.Name == title }
	win, ok := p.laptop.anyShows(isAsk, 30*time.Second)
	if !ok {
		p.t.Fatalf("step %d: nothing asks %q", p.n, title)
	}
	p.click(p.laptop, win, "#415", yes, func(n node) bool {
		for _, d := range p.laptop.findAll(win, isAsk) {
			if inside(named("button", yes), d)(n) {
				return true
			}
		}
		return false
	})
}

// Step 13: Home's public name was typed wrong, or changed: Add a phone
// shows the one phones use now, filled in, refuses a private one and one
// with no address before anything is signed, and takes the right one in
// a version of its own. The code after it holds the new name.
func (p *phones) wrongHome() {
	p.t.Helper()
	l := p.laptop
	home, _ := p.relayNames()
	field := starting("text field", "Public name or address")
	for i, want := range []struct{ was, host string }{{homeHost, home2Host}, {home2Host, homeHost}} {
		before := l.state().Network.Roster
		np := p.openAddPhone()
		name := fmt.Sprintf("tablet %d", i+1)
		l.typeIn(np, name)
		p.says(np, "Phones reach "+home+" at "+want.was+".")
		p.needs(l, np, "#413", "the name used now, in the field", func(n node) bool { return field(n) && n.Value == want.was })
		give := func(host string) {
			p.t.Helper()
			p.click(l, np, "#413", "Home's public name", field)
			l.key(np, "ctrl+a")
			l.typeIn(np, host)
			l.find(np, "the name typed", func(n node) bool { return field(n) && n.Value == host })
			p.click(l, np, "#413", "Use it", named("button", "Use it"))
		}
		// A private name, and one with no address, are no better.
		give("nas.lan")
		p.says(np, "nas.lan is a private name or address too")
		give("hoem.phones.test")
		p.says(np, "hoem.phones.test has no address: check the name")
		if v := l.state().Network.Roster; v != before {
			p.t.Fatalf("step %d: a refused name made version %d of %d", p.n, v, before)
		}
		give(want.host)
		p.vaultIfAsked(l)
		p.says(np, "Phones reach "+home+" at "+want.host+".")
		p.await("one version with the name", longest, func() string {
			if v := l.state().Network.Roster; v != before+1 {
				return fmt.Sprintf("version %d, not %d", v, before+1)
			}
			return ""
		})
		p.says(np, " answers on UDP "+portOf(p.homeWG)+" from outside")
		p.showCode(np)
		conf, err := wgphone.Parse(p.code(p.homeWG, ""))
		if err != nil {
			p.t.Fatal(err)
		}
		if at := net.JoinHostPort(want.host, portOf(p.homeWG)); conf.Endpoint != at {
			p.t.Fatalf("step %d: the code's endpoint is %s, not %s", p.n, conf.Endpoint, at)
		}
		p.closeAddPhone(np, "Close")
	}
}

// Step 14: Home on Wi-Fi, (b) (#413). picard's outside probe of Home
// succeeds, while a test hook drops the kakel's own UDP to Home, as a
// router without hairpin would: the page says Home answers from outside
// but not from this Wi-Fi, and to use picard here. The hook records
// where the kakel's probe went: Home's endpoint (Host:Port), not its
// LAN address. The phone then reaches T3 Code on desktop through
// picard.
// Home Wi-Fi ("Done when" step 5) is covered by steps 14 and 15 here,
// and by the user's real run in #416.
func (p *phones) noHairpin() {
	p.t.Helper()
	l := p.laptop
	home, picard := p.relayNames()
	p.hook(l, map[string]string{"op": "probes", "name": homeHost}, nil)
	np := p.openAddPhone()
	p.says(np, starts(home)+" answers on UDP "+portOf(p.homeWG)+" from outside ("+picard+" tried it)")
	p.says(np, "From this Wi-Fi, "+home+" can't be reached by its public name, as with many routers. On this Wi-Fi the phone will need "+picard)
	p.closeAddPhone(np, "Cancel")
	var went []string
	p.hook(l, map[string]string{"op": "probes"}, &went)
	if want := net.JoinHostPort(homeHost, portOf(p.homeWG)); !slices.Contains(went, want) {
		p.t.Fatalf("step %d: the laptop's tests went to %v, not %s", p.n, went, want)
	}
	ph := p.up(p.picardConf)
	if page := p.get(ph, "http://"+p.addrOf(p.deskID, portName).Addr+"/", http.StatusOK); page != p.t3Desk.says() {
		p.t.Fatalf("step %d: T3 Code on desktop through picard said %q", p.n, page)
	}
	ph.Close()
}

// Step 15: Home on Wi-Fi, (c) (#413). The outside probe made to fail:
// the page says the phone won't get in from mobile data either.
func (p *phones) noOutside() {
	p.t.Helper()
	home, _ := p.relayNames()
	closed := filepath.Join(p.picard.dir, "e2e-no-outside")
	if err := os.WriteFile(closed, nil, 0o600); err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = os.Remove(closed) }()
	np := p.openAddPhone()
	p.says(np, "The phone can't get in to "+home+" from the internet: check the router forwards UDP "+
		portOf(p.homeWG)+" to the hub's box. Until then it doesn't work on mobile data.")
	p.closeAddPhone(np, "Cancel")
}

// Step 16: not carried here (#411, #412). Through picard, T3 Code on nas
// (Home only) answers the "not carried here" page on its own port, and
// a reset on any other port of its address. A knock for it forged from
// picard (a test hook in the relay, #411) is refused by nas's check 2.
func (p *phones) notCarried() {
	p.t.Helper()
	picard := p.up(p.picardConf)
	defer picard.Close()
	t3 := p.addrOf(p.nasID, portName).Addr
	// The "not carried here" page on T3 Code's own port, and no knock.
	if page := p.get(picard, "http://"+t3+"/", http.StatusServiceUnavailable); !strings.Contains(page, "doesn't carry it") ||
		!strings.Contains(page, "turn on "+network.TunnelName(p.called(p.relay))+".") {
		p.t.Fatalf("step %d: through picard, T3 Code on nas said:\n%s", p.n, page)
	}
	host, _, _ := net.SplitHostPort(t3)
	p.reset(picard, net.JoinHostPort(host, p.unmappedPort(host)))
	if strings.Contains(p.server.log.String(), "stream to "+t3) {
		p.t.Fatalf("step %d: picard knocked nas for an address it doesn't carry:\n%s", p.n, p.server.log.String())
	}
	// picard compromised: a relay built for the tests skips its own check
	// of the entry's Via while the file is in its folder, and knocks nas
	// for T3 Code on nas. nas refuses it by its check 2.
	forge := filepath.Join(p.picard.dir, "e2e-carry-all")
	if err := os.WriteFile(forge, nil, 0o600); err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = os.Remove(forge) }()
	// nas's refusal comes back as a page saying why.
	if page := p.get(picard, "http://"+t3+"/", http.StatusServiceUnavailable); !strings.Contains(page, "its kakel said no: the hub that knocked may not carry that address") {
		p.t.Fatalf("step %d: the forged knock's page said:\n%s", p.n, page)
	}
	p.await("nas to refuse picard's forged knock by its check 2", 10*time.Second, func() string {
		if !strings.Contains(p.server.log.String(), "stream to "+t3) ||
			!strings.Contains(p.server.log.String(), "the hub that knocked may not carry that address") {
			return "nas's log:\n" + p.server.log.String()
		}
		if !strings.Contains(p.picard.log.String(), "its kakel refused: the hub that knocked may not carry that address") {
			return "picard's log:\n" + p.picard.log.String()
		}
		return ""
	})
}

// Step 17: unmapped (#411). An address nothing is mapped to, a port not
// mapped on a mapped address, and 443 on one: each a reset, at once.
func (p *phones) unmapped() {
	p.t.Helper()
	host, _, _ := net.SplitHostPort(p.addrOf(p.deskID, portName).Addr)
	for _, to := range []string{"10.98.99.250:80", net.JoinHostPort(host, p.unmappedPort(host)), net.JoinHostPort(host, "443")} {
		p.reset(p.phone, to)
	}
}

// unmappedPort is a port the address map has nothing at on host.
func (p *phones) unmappedPort(host string) string {
	p.t.Helper()
	used := map[string]bool{}
	for _, a := range p.laptop.state().Network.PhoneAddrs {
		if h, port, _ := net.SplitHostPort(a.Addr); h == host {
			used[port] = true
		}
	}
	for port := 8080; ; port++ {
		if s := strconv.Itoa(port); !used[s] {
			return s
		}
	}
}

// Step 18: Home's relay killed, and started again with the same -dir
// (#409): the phone's same config handshakes again and reaches T3 Code
// (carried since #411), its peers taken from the roster it stored.
func (p *phones) relayRestart() {
	p.t.Helper()
	p.relay.kill()
	p.relay.start()
	// Its peers come from the roster on its disk, before any kakel is back
	// to push one: the relay logs it as it starts, "WireGuard serves 1
	// phone from its stored roster" (#409).
	loaded := regexp.MustCompile(`(?i)\b` + strconv.Itoa(len(p.laptop.state().Network.Phones)) + ` phones?\b[^\n]*stored roster`)
	p.await("Home's relay to say, as it starts, that it loaded every phone from its stored roster", 5*time.Second, func() string {
		if !loaded.MatchString(p.relay.log.String()) {
			return "it said:\n" + p.relay.log.String()
		}
		return ""
	})
	if got := p.wireGuardOf(p.relay); got != p.homeWG {
		p.t.Fatalf("step %d: Home's WireGuard came back at %s, not %s, where the phone's config points", p.n, got, p.homeWG)
	}
	// The phone's own tunnel, as it was: a second tunnel with the same key
	// to the same relay would take its session away.
	a := p.addrOf(p.deskID, portName).Addr
	p.await("T3 Code on desktop through Home again", longest, func() string {
		r, err := p.phone.HTTP(5 * time.Second).Get("http://" + a + "/")
		if err != nil {
			return err.Error()
		}
		_ = r.Body.Close()
		return ""
	})
}

// Step 19: other phones untouched (#413, #409). With pixel's WebSocket
// open, a second phone is added and the map changed: the WebSocket stays
// up, as the relays change peers by difference, not replace_peers.
func (p *phones) othersUntouched() {
	p.t.Helper()
	// The WebSocket of step 8 died with Home in step 10: a fresh one,
	// once the Home tunnel has its handshake again.
	p.ws = p.freshWebSocket()
	p.echo(p.ws)
	np := p.openAddPhone()
	p.nameIt(np, "third")
	second := p.up(p.code(p.homeWG, ""))
	p.echo(p.ws)
	p.closeAddPhone(np, "Close")
	// The map changes under both: an address more, and gone again.
	const spare = "10.98.99.9:8080"
	// Its own address is taken, so the next free one is filled in.
	p.pickPort(np, "server", portName, "10.98.99.4:"+p.t3Nas.port)
	p.typeAddr(np, spare)
	p.addIt(np, p.nasID, portName, spare)
	p.echo(p.ws)
	// The second phone's WebSocket to it ends as it is deleted, and pixel's
	// goes on.
	doomed := p.webSocket(second, spare)
	p.echo(doomed)
	p.deleteAddr(np, spare)
	p.ended(doomed, p.server, spare, "nothing on this kakel is mapped at that address")
	p.echo(p.ws)
	// So does one through picard as picard is unticked, and not the one
	// through Home to the same address.
	_, name := p.relayNames()
	desk := p.addrOf(p.deskID, portName).Addr
	picard := p.up(p.picardConf)
	doomed = p.webSocket(picard, desk)
	p.echo(doomed)
	what := portName + " on desktop"
	p.click(p.laptop, np, "#414", name+" for "+what, func(n node) bool {
		return named("button", name)(n) && !n.Disabled && strings.Contains(n.Desc, " carries "+what+":")
	})
	p.vaultIfAsked(p.laptop)
	p.ended(doomed, p.desktop, desk, "may not carry that address")
	p.echo(p.ws)
	picard.Close()
	p.await("the change to be made", longest, func() string {
		if a := p.addrOf(p.deskID, portName); len(a.Via) != 1 {
			return fmt.Sprintf("carried by %v", a.Via)
		}
		return ""
	})
	p.carry(np, name, what, "think twice for "+portName)
	p.await("picard to carry it again", longest, func() string {
		if a := p.addrOf(p.deskID, portName); len(a.Via) != 2 {
			return fmt.Sprintf("carried by %v", a.Via)
		}
		return ""
	})
	p.echo(p.ws)
	if page := p.get(second, "http://"+p.addrOf(p.deskID, portName).Addr+"/", http.StatusOK); page != p.t3Desk.says() {
		p.t.Fatalf("step %d: T3 Code on desktop said %q to the second phone", p.n, page)
	}
	second.Close()
	p.echo(p.ws)
}

// ended wants ws, to the address at on the kakel k, ended by the roster
// that no longer allows it, and k's log to say why.
func (p *phones) ended(ws *websocket.Conn, k *kakel, at, why string) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), longest)
	defer cancel()
	if _, _, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
		p.t.Fatalf("step %d: the WebSocket to %s went on: %v", p.n, at, err)
	}
	// "had just ended" when the relay took the roster first and ended it.
	line := regexp.MustCompile(`(ended [^\n]*stream to ` + regexp.QuoteMeta(at) + `|stream to ` + regexp.QuoteMeta(at) + ` [^\n]*just ended) ?[^\n]*` + regexp.QuoteMeta(why))
	p.await("the kakel's log to say why the stream ended", longest, func() string {
		if log := k.log.String(); !line.MatchString(log) {
			return log
		}
		return ""
	})
}

// freshWebSocket opens a WebSocket to T3 Code on desktop through pixel's
// Home tunnel, waiting up to 15 s for the tunnel to handshake again.
func (p *phones) freshWebSocket() *websocket.Conn {
	p.t.Helper()
	a := p.addrOf(p.deskID, portName).Addr
	var ws *websocket.Conn
	p.await("a WebSocket to T3 Code on desktop through Home", 15*time.Second, func() string {
		var err error
		if ws, err = p.dialWebSocket(p.phone, a, 5*time.Second); err != nil {
			return err.Error()
		}
		return ""
	})
	return ws
}

// Step 20: Everything off on nas (#412, #411): T3 Code on nas answers
// the "Everything off" page, and nas's log says it refused a phone.
func (p *phones) everythingOff() {
	p.t.Helper()
	t3 := p.addrOf(p.nasID, portName).Addr
	said := len(p.server.log.String())
	p.hook(p.server, map[string]string{"op": "everything-off"}, nil)
	p.await("T3 Code on nas to say Everything is off", longest, func() string {
		r, err := p.phone.HTTP(5 * time.Second).Get("http://" + t3 + "/")
		if err != nil {
			return err.Error()
		}
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b), "its kakel has Everything off") {
			return fmt.Sprintf("%s:\n%s", r.Status, b)
		}
		return ""
	})
	if log := p.server.log.String()[said:]; !strings.Contains(log, "stream to "+t3) || !strings.Contains(log, "Everything is off on this kakel") {
		p.t.Fatalf("step %d: nas's log doesn't say it refused the phone:\n%s", p.n, log)
	}
	// SSH on nas, refused too, gets a reset.
	p.reset(p.phone, p.addrOf(p.nasID, sshName).Addr)
	p.server.stop()
	p.nasBack()
}

// Step 21: an older kakel (#411, #412). nas run from main as it was
// before phones is never knocked for one, and T3 Code on it answers the
// "too old" page.
func (p *phones) olderKakel() {
	p.t.Helper()
	exe := p.olderExe("nas run from it")
	if exe == "" {
		return
	}
	t3 := p.addrOf(p.nasID, portName).Addr
	p.server.stop()
	p.server = p.w.startServerFrom(exe, "nas's older kakel", p.serverHome,
		"-offer-port", portName+"="+p.t3Nas.addr, "-offer-port", sshName+"="+p.sshd.Addr())
	p.joined(p.server, 3)
	said := len(p.relay.log.String())
	p.await("Home to answer T3 Code on nas with the \"too old\" page", longest, func() string {
		r, err := p.phone.HTTP(5 * time.Second).Get("http://" + t3 + "/")
		if err != nil {
			return err.Error()
		}
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b), "its kakel is too old for phones") {
			return fmt.Sprintf("T3 Code on nas said %s:\n%s", r.Status, b)
		}
		if !strings.Contains(p.relay.log.String()[said:], "→ "+t3+": its kakel is too old to take phones' streams") {
			return "Home's log doesn't say nas is too old"
		}
		return ""
	})
	if log := p.server.log.String(); strings.Contains(log, "stream to "+t3) {
		p.t.Fatalf("step %d: an older nas was knocked for a phone:\n%s", p.n, log)
	}
	p.server.stop()
	p.nasBack()
}

// beforePhones is main as it was before phones: the last kakel that
// knows nothing of them.
const beforePhones = "8e5e048f"

// olderExe is kakel built from beforePhones, with the tests' own door as
// the one under test has, once for the test. It is "" where git can't
// reach the commit, as in a shallow clone: the part it was for is noted
// as left out. The worktree it is built in is in the test's folder, and
// gone from the repository's list once it is built.
func (p *phones) olderExe(what string) string {
	p.t.Helper()
	if p.older != "" {
		return p.older
	}
	root, err := clientbuild.SourceRoot()
	if err != nil {
		p.t.Fatal(err)
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		return cmd.CombinedOutput()
	}
	if out, err := git("cat-file", "-e", beforePhones+"^{commit}"); err != nil {
		p.waitsFor("main "+beforePhones, fmt.Sprintf("%s: git can't reach it: %v %s", what, err, bytes.TrimSpace(out)))
		return ""
	}
	dir := p.t.TempDir()
	tree := filepath.Join(dir, "kakel")
	defer func() {
		if out, err := git("worktree", "remove", "--force", tree); err != nil {
			p.t.Errorf("git worktree remove %s: %v\n%s", tree, err, out)
		}
	}()
	if out, err := git("worktree", "add", "--detach", tree, beforePhones); err != nil {
		p.t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	exe := filepath.Join(dir, "kakel-old")
	build := exec.Command("go", "build", "-tags", "e2e", "-o", exe, ".")
	build.Dir = tree
	if out, err := build.CombinedOutput(); err != nil {
		p.t.Fatalf("go build of %s: %v\n%s", beforePhones, err, out)
	}
	p.older = exe
	return exe
}

// Step 22: ⋯ › Give it a new key… on pixel (#415): the old config gets
// no handshake from either relay, the new codes work, and the addresses
// stay as they were.
func (p *phones) newKey() {
	p.t.Helper()
	p.oldConfs = []string{p.homeConf, p.picardConf}
	p.oldAddrs = p.laptop.state().Network.PhoneAddrs
	np := p.phoneMenu(phoneName, "Give it a new key…")
	p.answers("Give "+phoneName+" a new key?", "Give it a new key")
	p.vaultIfAsked(p.laptop)
	p.homeConf = p.code(p.homeWG, p.oldConfs[0])
	p.phone.Close()
	p.phone = p.up(p.homeConf)
	p.picardConf = p.code(p.picardWG, p.oldConfs[1])
	p.up(p.picardConf).Close()
	p.await("the start page's link", longest, func() string {
		if code := p.laptop.state().Network.Code; code+"/" != startPage {
			return "it shows the code before"
		}
		return ""
	})
	p.click(p.laptop, np, "#415", "Done", named("button", "Done"))
	p.keyNowhere(p.homeConf)
	for _, conf := range p.oldConfs {
		p.noHandshake(conf)
	}
	if got := p.laptop.state().Network.PhoneAddrs; !slices.EqualFunc(got, p.oldAddrs, func(a, b netPhoneAddr) bool {
		return a.Kakel == b.Kakel && a.Port == b.Port && a.Addr == b.Addr && slices.Equal(a.Via, b.Via)
	}) {
		p.t.Fatalf("step %d: the addresses changed with the new key: %+v, not %+v", p.n, got, p.oldAddrs)
	}
}

// noHandshake turns a tunnel on from conf and wants no handshake from
// its relay within 5 s.
func (p *phones) noHandshake(conf string) {
	p.t.Helper()
	ph, err := wgphone.Up(atHome(conf))
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(ph.Close)
	defer ph.Close()
	if err := ph.AwaitHandshake(5 * time.Second); err == nil {
		p.t.Fatalf("step %d: a dead config's handshake with %s", p.n, ph.Config.Endpoint)
	}
}

// Step 23: names on (#414, #412). With the switch on, every address has
// a name, and the codes of a phone added then say DNS = 10.98.99.1:
// t3.desktop.kakel resolves to T3 Code on desktop's address through
// either relay, example.com resolves, and nope.kakel does not. pixel,
// added while they were off, has its codes shown again, and they say it
// too, with no new version and the key it had (#415).
func (p *phones) namesOn() {
	p.t.Helper()
	l := p.laptop
	np := p.networkPane(l, p.lw)
	before := l.state().Network.Roster
	p.says(np, "Names don't work on a phone with a Private DNS provider set")
	p.click(l, np, "#414", "Names for phones", func(n node) bool { return named("switch", "Names for phones")(n) && !n.Disabled })
	p.vaultIfAsked(l)
	p.await("names on, with one for each address, in one version", longest, func() string {
		if n := l.state().Network; !n.PhoneNames || n.Roster != before+1 {
			return fmt.Sprintf("names %v, version %d of %d", n.PhoneNames, n.Roster, before)
		}
		return ""
	})
	for _, want := range []struct{ kakel, port, name string }{
		{p.deskID, portName, "t3.desktop.kakel"}, {p.nasID, portName, "t3.server.kakel"}, {p.nasID, sshName, "ssh.server.kakel"},
	} {
		if a := p.addrOf(want.kakel, want.port); a.Name != want.name {
			p.t.Fatalf("step %d: %s at %s is called %q, not %q", p.n, want.port, a.Addr, a.Name, want.name)
		}
	}
	p.says(np, " got their codes while names were off, so they don't know the names")
	p.codesAgain()
	np = p.openAddPhone()
	p.nameIt(np, "named")
	homeConf := p.code(p.homeWG, "")
	p.tablet = p.up(homeConf)
	picardConf := p.code(p.picardWG, homeConf)
	picard := p.up(picardConf)
	p.click(l, np, "#413", "Done", named("button", "Done"))
	// example.com is looked up through the relay only when this computer
	// can look it up itself: the relay forwards to the same servers.
	local, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_, err := net.DefaultResolver.LookupHost(local, "example.com")
	cancel()
	outside := err == nil
	if !outside {
		p.t.Logf("step %d: this computer can't look up example.com (%v): skipping that part", p.n, err)
	}
	host, _, _ := net.SplitHostPort(p.addrOf(p.deskID, portName).Addr)
	for _, ph := range []*wgphone.Phone{p.tablet, picard} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if ph.Config.DNS != startDNS {
			p.t.Fatalf("step %d: with names on, the code for %s says DNS %v, not %v", p.n, ph.Config.Endpoint, ph.Config.DNS, startDNS)
		}
		if got, err := ph.LookupHost(ctx, "t3.desktop.kakel"); err != nil || !slices.Equal(got, []string{host}) {
			p.t.Fatalf("step %d: t3.desktop.kakel through %s is %v, %v", p.n, ph.Config.Endpoint, got, err)
		}
		if outside {
			if _, err := ph.LookupHost(ctx, "example.com"); err != nil {
				p.t.Fatalf("step %d: example.com through %s: %v", p.n, ph.Config.Endpoint, err)
			}
		}
		var dnsErr *net.DNSError
		if got, err := ph.LookupHost(ctx, "nope.kakel"); !errors.As(err, &dnsErr) || !dnsErr.IsNotFound {
			p.t.Fatalf("step %d: nope.kakel through %s is %v, %v, not NXDOMAIN", p.n, ph.Config.Endpoint, got, err)
		}
		// The netstack resolver says "not found" for an empty NOERROR
		// answer too, so ask once more by hand and read the reply's code.
		if rc, err := rcodeOf(ctx, ph, "nope.kakel."); err != nil || rc != dnsmessage.RCodeNameError {
			p.t.Fatalf("step %d: nope.kakel through %s answers %v, %v, not NXDOMAIN", p.n, ph.Config.Endpoint, rc, err)
		}
	}
	picard.Close()
}

// codesAgain shows pixel's codes again and steps through both, now that
// names are on.
func (p *phones) codesAgain() {
	p.t.Helper()
	l := p.laptop
	key := regexp.MustCompile(`PrivateKey = \S+`)
	before := l.state().Network.Roster
	np := p.phoneMenu(phoneName, "Show the codes again…")
	p.vaultIfAsked(l)
	was := p.homeConf
	p.homeConf = p.code(p.homeWG, was)
	if key.FindString(p.homeConf) != key.FindString(was) {
		p.t.Fatalf("step %d: the codes shown again hold another key", p.n)
	}
	p.phone.Close()
	p.phone = p.up(p.homeConf)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := p.phone.LookupHost(ctx, "t3.desktop.kakel"); err != nil {
		p.t.Fatalf("step %d: pixel, with its codes shown again, looks up t3.desktop.kakel: %v", p.n, err)
	}
	p.click(l, np, "#415", "Next", named("button", "Next"))
	p.picardConf = p.code(p.picardWG, p.picardConf)
	p.click(l, np, "#415", "Next", named("button", "Next"))
	p.click(l, np, "#415", "Done", named("button", "Done"))
	if v := l.state().Network.Roster; v != before {
		p.t.Fatalf("step %d: showing the codes again signed version %d, from %d", p.n, v, before)
	}
}

// rcodeOf sends one A query for name to the relay's DNS through ph and
// returns the reply's response code.
func rcodeOf(ctx context.Context, ph *wgphone.Phone, name string) (dnsmessage.RCode, error) {
	q, err := dnsmessage.NewName(name)
	if err != nil {
		return 0, err
	}
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 0x6b6b, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: q, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}
	out, err := msg.Pack()
	if err != nil {
		return 0, err
	}
	c, err := ph.DialContext(ctx, "udp", netip.AddrPortFrom(startDNS, 53).String())
	if err != nil {
		return 0, err
	}
	defer c.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	if _, err := c.Write(out); err != nil {
		return 0, err
	}
	buf := make([]byte, 1500)
	n, err := c.Read(buf)
	if err != nil {
		return 0, err
	}
	var reply dnsmessage.Message
	if err := reply.Unpack(buf[:n]); err != nil {
		return 0, err
	}
	if reply.ID != msg.ID {
		return 0, fmt.Errorf("reply ID %#x, asked %#x", reply.ID, msg.ID)
	}
	return reply.RCode, nil
}

// Step 24: ⋯ › Remove from network… on pixel (#415): within 5 seconds
// the open WebSocket ends and its row goes, and from then on neither relay
// takes a handshake from its config.
func (p *phones) remove() {
	p.t.Helper()
	// Before: a WebSocket that answers through Home, which proves the
	// Home config handshakes, and the picard config's handshake, so what
	// follows proves Remove did it.
	p.ws = p.freshWebSocket()
	p.echo(p.ws)
	p.up(p.picardConf).Close()
	// The secrets are open since step 23, so the click is all it takes.
	p.phoneMenu(phoneName, "Remove from network…")
	p.answers("Remove "+phoneName+" from Home?", "Remove")
	clicked := time.Now()
	ctx, cancel := context.WithDeadline(context.Background(), clicked.Add(5*time.Second))
	defer cancel()
	if _, _, err := p.ws.Read(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		p.t.Fatalf("step %d: pixel's WebSocket still open 5 s after it was removed: %v", p.n, err)
	}
	p.phone.Close()
	// The row goes once every relay has taken the phone off.
	p.await("pixel's row to go, within 5 s of the click", time.Until(clicked.Add(5*time.Second)), func() string {
		np := p.networkPane(p.laptop, p.lw)
		if p.laptop.shows(np, named("button", "More for "+phoneName), 0) {
			return "it is still there"
		}
		return ""
	})
	// Only now: a relay ends the connections before it takes the peer away,
	// so for a moment after the WebSocket ended a handshake still works,
	// and reaches nothing.
	for _, conf := range []string{p.homeConf, p.picardConf} {
		p.noHandshake(conf)
	}
}

// removeKakel removes dev from the network with the menu of its card in
// Machines, on the admin kakel k in window win.
func (p *phones) removeKakel(k *kakel, win string, dev netDevice) {
	p.t.Helper()
	k.command(win, "Go to Machines")
	k.reveal(win, dev.Name+"'s card", named("group", dev.Name))
	p.click(k, win, "#355", dev.Name+"'s menu", onCard(dev.Name, named("button", "ellipsis")))
	p.click(k, win, "#355", "Remove from network…", named("menu item", "Remove from network…"))
	remove := func(n node) bool { return n.shown() && named("button", "Remove")(n) }
	p.vaultIfAsked(k, func() bool { _, ok := k.anyShows(remove, 0); return ok })
	ask, ok := k.anyShows(remove, 30*time.Second)
	if !ok {
		p.t.Fatalf("step %d: Remove from network… asks no question with a Remove button", p.n)
	}
	p.click(k, ask, "#355", "Remove", remove)
}

// Step 25: an older admin kakel (#414). The laptop's twin, run from main
// as it was before phones, joins with an admin key of its own and
// removes nas. It knows nothing of phone addresses, so nas's stay in the
// roster, leading nowhere: the laptop shows them grey, saying why, and
// Delete clears them. What phones reach on the desktop is as it was.
func (p *phones) olderAdmin() {
	p.t.Helper()
	exe := p.olderExe("nas removed by an older admin kakel")
	if exe == "" {
		return
	}
	l := p.laptop
	nas := []string{p.addrOf(p.nasID, portName).Addr, p.addrOf(p.nasID, sshName).Addr}
	invite := p.invite("Laptop or desktop")
	home := p.w.newComputer("twin")
	sshKey(p.t, home)
	twin := p.w.startFrom(exe, "the twin's older kakel", home)
	win := twin.front()
	p.joinAsAdmin(twin, win, invite, 4)

	dev := netDevice{}
	p.await("nas among the twin's kakels", longest, func() string {
		for _, d := range twin.state().Network.Devices {
			if d.ID == p.nasID {
				dev = d
				return ""
			}
		}
		return "no nas"
	})
	p.removeKakel(twin, win, dev)
	p.await("the laptop to see nas removed, its addresses still in the roster", longest, func() string {
		n := l.state().Network
		if slices.ContainsFunc(n.Devices, func(d netDevice) bool { return d.ID == p.nasID }) || len(n.PhoneAddrs) != 3 {
			return fmt.Sprintf("devices %+v, addresses %+v", n.Devices, n.PhoneAddrs)
		}
		return ""
	})
	np := p.networkPane(l, p.lw)
	p.await("both of nas's addresses grey, and no other", longest, func() string {
		nodes, err := l.read(np)
		if err != nil {
			return err.Error()
		}
		grey := 0
		for _, n := range nodes {
			if n.shown() && strings.Contains(n.Name, "The kakel this led to is no longer in your network") {
				grey++
			}
		}
		if grey != 2 {
			return fmt.Sprintf("%d rows say their kakel is gone:\n%s", grey, said(nodes))
		}
		return ""
	})
	for _, at := range nas {
		p.deleteAddr(np, at)
	}
	if m := l.state().Network.PhoneAddrs; len(m) != 1 || m[0].Kakel != p.deskID {
		p.t.Fatalf("step %d: with nas's addresses deleted, the map is %+v", p.n, m)
	}
	desk := p.addrOf(p.deskID, portName).Addr
	if page := p.get(p.tablet, "http://"+desk+"/", http.StatusOK); page != p.t3Desk.says() {
		p.t.Fatalf("step %d: T3 Code on desktop said %q", p.n, page)
	}
	p.await("Home to reset what led to nas", longest, func() string {
		for _, at := range nas {
			if c, err := p.tablet.Dial("tcp", at, 5*time.Second); err == nil {
				_ = c.Close()
				return at + " still answers"
			}
		}
		return ""
	})
}

// get fetches url through the phone's tunnel, wants the status code,
// and is the body.
func (p *phones) get(ph *wgphone.Phone, url string, code int) string {
	p.t.Helper()
	r, err := ph.HTTP(10 * time.Second).Get(url)
	if err != nil {
		p.t.Fatalf("step %d: %s through %s: %v", p.n, url, ph.Config.Endpoint, err)
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != code {
		p.t.Fatalf("step %d: %s through %s: %s, not %d, %v:\n%s", p.n, url, ph.Config.Endpoint, r.Status, code, err, b)
	}
	return string(b)
}

// reset dials addr through the phone's tunnel and wants it refused
// within a second, not left to time out.
func (p *phones) reset(ph *wgphone.Phone, addr string) {
	p.t.Helper()
	start := time.Now()
	c, err := ph.Dial("tcp", addr, 10*time.Second)
	took := time.Since(start)
	if err == nil {
		_ = c.Close()
		p.t.Fatalf("step %d: %s through %s took the connection", p.n, addr, ph.Config.Endpoint)
	}
	if took > time.Second || errors.Is(err, context.DeadlineExceeded) {
		p.t.Fatalf("step %d: %s through %s: %v after %v, not a reset within a second", p.n, addr, ph.Config.Endpoint, err, took)
	}
}

// webSocket opens a WebSocket to T3 Code at addr through the tunnel.
func (p *phones) webSocket(ph *wgphone.Phone, addr string) *websocket.Conn {
	p.t.Helper()
	ws, err := p.dialWebSocket(ph, addr, 10*time.Second)
	if err != nil {
		p.t.Fatalf("step %d: %v", p.n, err)
	}
	return ws
}

// dialWebSocket opens a WebSocket to T3 Code at addr through the tunnel,
// giving up after within. The test closes it at its end.
func (p *phones) dialWebSocket(ph *wgphone.Phone, addr string, within time.Duration) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{HTTPClient: ph.HTTP(0)})
	if err != nil {
		return nil, fmt.Errorf("a WebSocket to %s through %s: %w", addr, ph.Config.Endpoint, err)
	}
	p.t.Cleanup(func() { _ = ws.CloseNow() })
	return ws, nil
}

// echo sends a line on ws and wants it back, as a prompt and its answer.
func (p *phones) echo(ws *websocket.Conn) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	want := fmt.Sprintf("prompt at step %d", p.n)
	if err := ws.Write(ctx, websocket.MessageText, []byte(want)); err != nil {
		p.t.Fatalf("step %d: the WebSocket: %v", p.n, err)
	}
	if _, got, err := ws.Read(ctx); err != nil || string(got) != want {
		p.t.Fatalf("step %d: the WebSocket answered %q, %v", p.n, got, err)
	}
}

// shell signs in to the sshd at addr through the tunnel, opens a shell,
// and has it echo a line, as ssh from Termux does.
func (p *phones) shell(ph *wgphone.Phone, addr string) {
	p.t.Helper()
	c, err := ph.Dial("tcp", addr, 10*time.Second)
	if err != nil {
		p.t.Fatalf("step %d: SSH at %s through %s: %v", p.n, addr, ph.Config.Endpoint, err)
	}
	host := p.sshd.HostKey()
	conn, chans, reqs, err := ssh.NewClientConn(c, addr, &ssh.ClientConfig{
		User:            "phone",
		Auth:            []ssh.AuthMethod{ssh.Password(sshtest.Password)},
		HostKeyCallback: ssh.FixedHostKey(host),
		Timeout:         10 * time.Second,
	})
	if err != nil {
		_ = c.Close()
		p.t.Fatalf("step %d: SSH at %s through %s: %v", p.n, addr, ph.Config.Endpoint, err)
	}
	client := ssh.NewClient(conn, chans, reqs)
	defer func() { _ = client.Close() }()
	s, err := client.NewSession()
	if err != nil {
		p.t.Fatalf("step %d: an SSH session at %s: %v", p.n, addr, err)
	}
	defer func() { _ = s.Close() }()
	in, err := s.StdinPipe()
	if err != nil {
		p.t.Fatal(err)
	}
	var out lockedBuffer
	s.Stdout = &out
	if err := s.Shell(); err != nil {
		p.t.Fatalf("step %d: a shell at %s: %v", p.n, addr, err)
	}
	_, _ = io.WriteString(in, "hello from the phone\n")
	p.await("the shell to echo the phone's line", 10*time.Second, func() string {
		if !strings.Contains(out.String(), "hello from the phone") {
			return fmt.Sprintf("it said %q", out.String())
		}
		return ""
	})
}

// portOf is the port of a host:port.
func portOf(addr string) string {
	_, port, _ := net.SplitHostPort(addr)
	return port
}

// standIn stands in for T3 Code on one kakel's computer: a page that
// says which, and a WebSocket at /ws that echoes, on 127.0.0.1 and a
// port of its own, as T3 Code has 3773.
type standIn struct {
	machine, addr, port string
}

func newStandIn(t *testing.T, machine string) *standIn {
	t.Helper()
	s := &standIn{machine: machine}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.addr, s.port = l.Addr().String(), portOf(l.Addr().String())
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, s.says()) })
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		// From any origin: the phone's page is at 10.98.99.x.
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		for {
			typ, b, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if err := c.Write(r.Context(), typ, b); err != nil {
				return
			}
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return s
}

// says is what its page says.
func (s *standIn) says() string { return "T3 Code on " + s.machine }

// netPhone is one of the network's phones, as /state says it.
type netPhone struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Address   string    `json:"address"`
	Key       string    `json:"key"`
	KeptBy    string    `json:"keptBy"`
	Through   string    `json:"through"`
	Handshake time.Time `json:"handshake"`
}

// netPhoneAddr is one entry of the address map, as /state says it.
type netPhoneAddr struct {
	Kakel string   `json:"kakel"`
	Port  string   `json:"port"`
	Addr  string   `json:"addr"`
	Name  string   `json:"name"`
	Via   []string `json:"via"`
}
