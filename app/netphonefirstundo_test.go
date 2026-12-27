package app

import (
	"bufio"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// stepAt says where add has its steps called label, -1 for nowhere.
func stepAt(add *NetPhoneAdd, label string) int {
	return slices.IndexFunc(add.Steps, func(s NetPhoneStep) bool { return s.Label == label })
}

// Shown again, and after a new key, a phone's codes have its code at home:
// its tunnel there may be in use, and a new key makes it dead.
func TestCodesAgainHaveTheCodeAtHome(t *testing.T) {
	homeAt(t)
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"192.0.2.1"}) })
	a := p.a
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the tunnel tried from here", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Why == "" })
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	first := codes(t, a, "Add a phone")
	a.handle(NetworkPhoneDone{})
	if len(first) != 2 {
		t.Fatalf("added with %d codes", len(first))
	}
	id := a.net.roster.Phones[0].ID

	a.handle(NetworkPhoneCodes{ID: id})
	if again := codes(t, a, "pixel's codes"); !slices.Equal(again, first) {
		t.Errorf("shown again there are %d codes, not the same 2", len(again))
	}
	a.handle(NetworkPhoneDone{})

	a.handle(NetworkPhoneNewKey{ID: id})
	answerAll(t, "Give pixel a new key?", a)
	after := codes(t, a, "pixel's new codes")
	if len(after) != 2 || !strings.Contains(after[1], "Endpoint = 127.0.0.1:") {
		t.Fatalf("after a new key there are %d codes", len(after))
	}
	if after[1] == first[1] {
		t.Fatal("the code at home has the old key")
	}
	noInvalid(t, p)
}

// nothingLeft waits until this kakel offers only T3 Code, and no phone
// address is in the network.
func (p phoneTest) nothingLeft(t *testing.T) {
	t.Helper()
	a := p.a
	waitFor(t, a, "what was made to be taken back", func() bool {
		return a.net.busy == "" && a.net.phoneFor.note == nil && len(a.net.roster.PhoneAddrs) == 0 && p.offersT3(t)
	})
	noted(t, a)
}

// offersT3 reports whether T3 Code is all this kakel offers, here and in
// the record the others read.
func (p phoneTest) offersT3(t *testing.T) bool {
	t.Helper()
	own, err := p.a.net.m.OwnPorts()
	if err != nil {
		t.Fatal(err)
	}
	t3 := []netmember.Port{{Name: "T3 Code", Addr: "127.0.0.1:3773"}}
	return slices.Equal(own, t3) && slices.Equal(p.a.phoneOwnPorts(), t3)
}

// toName opens Add a phone, with T3 Code offered and picked and the port
// 8080 typed, and goes on to the name once its tunnels are tried.
func (p phoneTest) toName(t *testing.T) {
	t.Helper()
	a := p.a
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.handle(NetworkOffer{Ports: []netmember.Port{{Name: "T3 Code", Addr: "127.0.0.1:3773"}}})
	waitFor(t, a, "the port offered", func() bool { _, ok := a.phonePort(a.net.info.Device, "T3 Code"); return ok })
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "what the phone is for", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.For != nil })
	p.forT3(t)
}

func (p phoneTest) forT3(t *testing.T) {
	t.Helper()
	a := p.a
	a.handle(NetworkPhoneFor{Picked: []NetPhonePick{{Kakel: a.net.info.Device, Port: "T3 Code"}}, Other: "8080"})
	waitFor(t, a, "the name's step", func() bool {
		add := a.st.Network.PhoneAdd
		return add.For == nil && add.Why == "" && a.net.busy == "" && add.Relays[0].Here.Tone != ""
	})
}

// Closed while it makes what the phone is for, or adds the phone, the page
// takes back the port it offered and the addresses it gave, and no more:
// the port offered before stays.
func TestAddAPhoneClosedTakesBackWhatItOffered(t *testing.T) {
	for _, during := range []string{"Sharing port 8080 with your computers…", "Giving the phone its addresses…", "Adding pixel to the network…"} {
		t.Run(during, func(t *testing.T) {
			p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"127.0.0.1"}) })
			a := p.a
			p.toName(t)
			a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
			waitFor(t, a, during, func() bool { return a.net.busy == during })
			a.handle(NetworkPhoneDone{})
			waitFor(t, a, "the page's work to end", func() bool { return p.said.has("this kakel no longer shares Port 8080") })
			p.nothingLeft(t)
			if len(a.net.roster.Phones) != 0 {
				t.Fatalf("a phone is left: %+v", a.net.roster.Phones)
			}
			a.handle(NetworkPhoneAdd{})
			waitFor(t, a, "the question again", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.For != nil })
			noInvalid(t, p)
		})
	}
}

// A relay that stops as the addresses are made: the port isn't offered any
// more, the page says what phones can still open, and logs it, and Back
// works, so something else can be picked. Opened anew it asks what the
// phone is for. The addresses go as the relay answers again, also when
// kakel was started again in between.
func TestARelayGoneTakesTheAddressesBackLater(t *testing.T) {
	for _, when := range []string{"as the map is signed", "as the phone is added"} {
		t.Run(when, func(t *testing.T) {
			var proxy *cutProxy
			p := startPhoneTestBehind(t, false, func(addr string) string {
				proxy = newCutProxy(t, addr)
				return proxy.ln.Addr().String()
			})
			a := p.a
			c := cutPhone{phoneTest: p, proxy: proxy, homePin: p.srv.Pin()}
			onHub := func() int { return len(c.rosterOn(proxy.to, c.homePin).PhoneAddrs) }
			p.toName(t)
			if when == "as the map is signed" {
				// The relay has the map, and its answer is lost.
				proxy.setBefore(func() {
					if onHub() == 2 {
						proxy.setCut(true)
					}
				})
			}
			a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
			if when == "as the phone is added" {
				waitFor(t, a, "the phone being added", func() bool { return a.net.busy == "Adding pixel to the network…" })
				proxy.setCut(true)
			}
			waitFor(t, a, "what phones can still open said", func() bool {
				n := a.st.Network
				return n.Form == "phone" && strings.Contains(n.Problem, "so your phones can still open T3 Code at 10.98.99.2:3773: ")
			})
			proxy.setBefore(nil)
			// Port 8080 is offered no more, so nothing opens it.
			if strings.Contains(a.st.Network.Problem, "8080") {
				t.Errorf("it says phones open 8080: %q", a.st.Network.Problem)
			}
			if !p.said.has("ouldn't take back yet what the phone was to open") {
				t.Fatal("it is not in the Window Log")
			}
			if !p.offersT3(t) {
				t.Fatalf("still offered: %+v", a.phoneOwnPorts())
			}
			if onHub() != 2 {
				t.Fatalf("the relay has %d addresses", onHub())
			}
			a.handle(NetworkPhoneForBack{})
			if f := a.st.Network.PhoneAdd.For; f == nil || f.Other != "8080" {
				t.Fatalf("Back leads to %+v", f)
			}
			a.handle(NetworkPhoneDone{})
			a.handle(NetworkPhoneAdd{})
			waitFor(t, a, "the question again", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.For != nil })
			a.handle(NetworkPhoneDone{})
			// Started again, kakel still knows.
			if left := noted(t, a); left == nil || len(left.Addrs) != 2 || left.Offer != nil {
				t.Fatalf("to take back: %+v", left)
			}
			proxy.setCut(false)
			p.nothingLeft(t)
			if onHub() != 0 {
				t.Fatalf("the relay has %d addresses", onHub())
			}
		})
	}
}

// The same with a hub that stops for good once it has the addresses:
// nothing is left offered, the question comes again, and what is said
// never names the hub by its made-up name.
func TestAHubGoneLeavesNothingOffered(t *testing.T) {
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"127.0.0.1"}) })
	a := p.a
	p.toName(t)
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the phone being added", func() bool { return a.net.busy == "Adding pixel to the network…" })
	if len(a.net.roster.PhoneAddrs) != 2 {
		t.Fatalf("the addresses are %+v", a.net.roster.PhoneAddrs)
	}
	_ = p.srv.Close()
	waitFor(t, a, "the phone not added", func() bool { return strings.Contains(a.st.Network.Problem, "ouldn't add pixel") })
	waitFor(t, a, "what phones can still open said", func() bool {
		return strings.Contains(a.st.Network.Problem, "kakel takes it back once your hubs answer")
	})
	noInvalid(t, p)
	if !p.offersT3(t) {
		t.Fatalf("still offered: %+v", a.phoneOwnPorts())
	}
	a.handle(NetworkPhoneDone{})
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the question again", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.For != nil })
	noInvalid(t, p)
}

// With a relay away, nothing is offered to anybody: that is asked first.
// The page says that a phone waits for every relay, and Back still works.
func TestNothingIsOfferedWithARelayAway(t *testing.T) {
	p := startPhoneTest(t, false)
	a := p.a
	s, _, _ := p.secondRelay(t)
	p.toName(t)
	_ = s.Close()
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the refusal", func() bool { return strings.Contains(a.st.Network.Problem, "ouldn't add pixel") })
	if p.said.has("Port 8080 at") || !p.offersT3(t) || len(a.net.roster.PhoneAddrs) != 0 {
		t.Fatalf("offered %+v, with %d addresses", a.phoneOwnPorts(), len(a.net.roster.PhoneAddrs))
	}
	a.handle(NetworkPhoneForBack{})
	if a.st.Network.PhoneAdd.For == nil {
		t.Fatal("Back does nothing")
	}
	a.handle(NetworkPhoneTry{})
	waitFor(t, a, "the relay away", func() bool {
		return strings.Contains(a.st.Network.PhoneAdd.Relays[1].Says.Text, "A phone, and what it opens, can be added once every hub answers.")
	})
}

// Every relay with WireGuard carries what the phone is for, so either
// code opens it, though new addresses are carried by the first alone.
func TestEveryHubCarriesTheFirstAddresses(t *testing.T) {
	p := startPhoneTest(t, false)
	a := p.a
	s, _, _ := p.secondRelay(t)
	if _, err := s.StartWireGuard("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	p.toName(t)
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	r := a.net.roster
	if len(r.PhoneAddrs) != 2 || len(r.WireGuardRelays()) != 2 {
		t.Fatalf("%d addresses, %d relays with WireGuard", len(r.PhoneAddrs), len(r.WireGuardRelays()))
	}
	for _, pa := range r.PhoneAddrs {
		for _, rl := range r.WireGuardRelays() {
			if !pa.Carries(rl.WireGuard.Key) {
				t.Errorf("%s doesn't carry %s", rl.Address, pa.Port)
			}
		}
	}
	a.handle(NetworkPhoneNext{Step: 1})
	if c := a.st.Network.PhoneAdd.Code; c.Start || len(c.Carries) != 2 {
		t.Fatalf("the second code opens %q", c.Carries)
	}
}

// The port typed is on this computer, or it is refused in words that say
// so.
func TestThePortTypedIsOnThisComputer(t *testing.T) {
	for typed, want := range map[string]string{
		"": "", " 8080 ": "127.0.0.1:8080", "localhost:9000": "127.0.0.1:9000", "LocalHost:9000": "127.0.0.1:9000",
		"127.0.0.1:9000": "127.0.0.1:9000", "[::1]:9000": "[::1]:9000",
	} {
		if got, err := phoneOtherPort(typed); err != nil || got != want {
			t.Errorf("%q is %q, %v", typed, got, err)
		}
	}
	for typed, why := range map[string]string{
		"nas:9000": "is not on this computer", "192.168.1.5:9000": "is not on this computer", "[fd00::1]:9000": "is not on this computer",
		"eighty": "is a name: this field takes a program's port number", "0": "is not a port", "65536": "is not a port", "localhost:x": "is not a port",
		"nas": "is a name: this field takes a program's port number",
	} {
		if got, err := phoneOtherPort(typed); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%q is %q, %v", typed, got, err)
		}
	}
}

// The port of this computer's SSH, typed, is offered as SSH once it
// answers there, as by Share this computer's SSH.
func TestSSHTypedMustAnswer(t *testing.T) {
	wasAt, wasOS, wasWithin := sshHere, sshHereOS, sshHereWithin
	t.Cleanup(func() { sshHere, sshHereOS, sshHereWithin = wasAt, wasOS, wasWithin })
	// Nothing answers there now, and the test listens there later: a port
	// the system hands out to nobody by itself meanwhile.
	port := testport.TCP(t)
	sshHere, sshHereOS, sshHereWithin = testport.Local(port), "linux", time.Second
	number := strconv.Itoa(port)
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"127.0.0.1"}) })
	a := p.a
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "what the phone is for", func() bool { return a.st.Network.PhoneAdd != nil })
	waitFor(t, a, "the relays asked", func() bool { return a.net.busy == "" && a.st.Network.PhoneAdd.Why == "" })
	a.handle(NetworkPhoneFor{Other: number})
	waitFor(t, a, "the refusal", func() bool {
		return a.net.busy == "" && strings.Contains(a.st.Network.Problem, "where this computer's SSH server would")
	})
	if a.st.Network.PhoneAdd.For == nil || !p.said.has("where this computer's SSH server would") {
		t.Fatal("the page went on, or the refusal is not in the Window Log")
	}
	ln, err := net.Listen("tcp", sshHere)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			w := bufio.NewWriter(c)
			_, _ = w.WriteString("SSH-2.0-OpenSSH_9.6\r\n")
			_ = w.Flush()
			_ = c.Close()
		}
	}()
	a.handle(NetworkPhoneFor{Other: number})
	waitFor(t, a, "the name", func() bool { return a.st.Network.PhoneAdd.For == nil })
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	if own := a.phoneOwnPorts(); len(own) != 1 || own[0] != (netmember.Port{Name: "SSH", Addr: sshHere}) {
		t.Fatalf("offered %+v", own)
	}
}

// The code at home ticks only for a handshake from a private address: not
// for one from the internet, from a carrier's shared address, or from
// nowhere told.
func TestTheCodeAtHomeTicksForAPrivateAddress(t *testing.T) {
	was := phoneHomeOf
	phoneHomeOf = func(*netmember.Member, network.Relay) string { return "192.168.1.20:24873" }
	t.Cleanup(func() { phoneHomeOf = was })
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"192.0.2.1"}) })
	a := p.a
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the tunnel tried from here", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Why == "" })
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	a.handle(NetworkPhoneNext{Step: 1})
	home := stepAt(a.st.Network.PhoneAdd, "At home")
	ph, at := a.net.roster.Phones[0], time.Now().Unix()-100
	seen := func(from string) {
		at++
		go a.phonesSeen(a.net.m, p.addr, []relay.PhoneStatus{{ID: ph.ID, Key: phoneKeyText(ph.WireGuard), Handshake: at, Endpoint: from}})
		waitFor(t, a, "the handshake", func() bool { return a.net.phoneList.shakes[ph.ID][p.addr] == at })
	}
	ticked := func() bool { return a.st.Network.PhoneAdd.Steps[home].Done }
	for _, from := range []string{"203.0.113.9:4021", "203.0.113.9:4021", "", "100.64.3.4:4021", "[2001:db8::7]:4021"} {
		if seen(from); ticked() {
			t.Fatalf("a handshake from %q ticks the code at home", from)
		}
	}
	if !a.st.Network.PhoneAdd.Steps[home-1].Done {
		t.Fatal("the other code isn't ticked")
	}
	for _, from := range []string{"192.168.1.31:4021", "[::ffff:10.0.0.7]:4021", "[fd12::7]:4021"} {
		if !phoneAtHome(from) {
			t.Errorf("%s is not at home", from)
		}
	}
	if seen("192.168.1.31:4021"); !ticked() {
		t.Fatal("a handshake from the LAN doesn't tick the code at home")
	}
}

// Show the code waits until the hub's tunnel was tried from here: whether
// the phone needs a code at home follows from that. With no answer in
// time the page goes on, with that code.
func TestShowTheCodeWaitsForTheTestFromHere(t *testing.T) {
	homeAt(t)
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"192.0.2.1"}) })
	a := p.a
	a.handle(NetworkPhoneAdd{})
	const waits = "Wait for kakel to try 192.0.2.1 from this Wi-Fi"
	waitFor(t, a, "the wait", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Why == waits })
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	if a.net.busy != "" || len(a.net.roster.Phones) != 0 || !strings.Contains(a.st.Network.Problem, waits) {
		t.Fatalf("it didn't wait: busy %q, %q", a.net.busy, a.st.Network.Problem)
	}
	a.handle(NetworkPhoneDone{})

	within := phoneHereWithin
	t.Cleanup(func() { phoneHereWithin = within })
	phoneHereWithin = 50 * time.Millisecond
	a.handle(NetworkPhoneAdd{})
	// The test from here itself gives up after five seconds.
	waitFor(t, a, "the page to go on before the test is over", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Why == "" })
	if a.net.adding.relays[0].here.done {
		t.Fatal("it waited for the test")
	}
	if l := a.st.Network.PhoneAdd.Relays[0].Here; !strings.Contains(l.Text, "hasn't answered yet. The phone gets a second code") {
		t.Fatalf("the line from here says %+v", l)
	}
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	if stepAt(a.st.Network.PhoneAdd, "At home") < 0 {
		t.Fatalf("there is no code at home: %+v", a.st.Network.PhoneAdd.Steps)
	}
}

// A hub that answers at its public name from here gives no code at home.
func TestAHubThatAnswersGivesNoCodeForHome(t *testing.T) {
	homeAt(t)
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"127.0.0.1"}) })
	a := p.a
	a.handle(NetworkPhoneAdd{})
	p.tried(t)
	if l := a.st.Network.PhoneAdd.Relays[0].Here; l.Tone != "good" {
		t.Fatalf("from here it says %+v", l)
	}
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	if add := a.st.Network.PhoneAdd; stepAt(add, "At home") >= 0 || len(a.net.adding.codes) != 1 {
		t.Fatalf("there is a code at home: %+v", add.Steps)
	}
}
