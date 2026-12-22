package app

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// phoneTest is a laptop on a network of its own, whose relay runs
// WireGuard, with what it logs kept.
type phoneTest struct {
	netLaptop
	a    *app
	said *syncLog
	home string
}

// startPhoneTest starts one. The relay is at 127.0.0.1, which phones
// can't reach: private says whether kakel is to notice.
func startPhoneTest(t *testing.T, private bool) phoneTest {
	t.Helper()
	return startPhoneTestBehind(t, private, func(addr string) string { return addr })
}

// startPhoneTestBehind is startPhoneTest with the relay reached at what
// behind makes of its own address.
func startPhoneTestBehind(t *testing.T, private bool, behind func(addr string) string) phoneTest {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user")
	}
	return phoneTestOn(t, private, func() netLaptop {
		l := startNetLaptopBehind(t, behind)
		if _, err := l.srv.StartWireGuard("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		return l
	})
}

// phoneTestOn is startPhoneTest on the network start makes, whose relay
// already runs WireGuard.
func phoneTestOn(t *testing.T, private bool, start func() netLaptop) phoneTest {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user")
	}
	said := &syncLog{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	was := phoneHostOf
	phoneHostOf = func(rl network.Relay) string {
		if private {
			return was(rl)
		}
		return "203.0.113.7"
	}
	l := start()
	a := netApp(t)
	t.Cleanup(func() {
		a.phoneDone()
		// What looked up the relays' names is done before the name of the
		// test goes.
		a.net.mu.Lock()
		phoneHostOf = was
		a.net.mu.Unlock()
	})
	l.joined(t, a, network.RoleAdmin)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	return phoneTest{netLaptop: l, a: a, said: said, home: home}
}

// phoneItems are the phone keys in the secrets.
func (p phoneTest) phoneItems(t *testing.T) []secrets.Item {
	t.Helper()
	items, err := p.a.secrets.Items()
	if err != nil {
		t.Fatal(err)
	}
	var out []secrets.Item
	for _, it := range items {
		if it.Kind == secrets.PhoneKey {
			out = append(out, it)
		}
	}
	return out
}

// secondRelay adds a relay to the network, picard, and is its server,
// its address and its folder.
func (p phoneTest) secondRelay(t *testing.T) (*relay.NetworkServer, string, string) {
	t.Helper()
	return p.secondRelayBehind(t, func(addr string) string { return addr })
}

// secondRelayBehind is secondRelay, with the relay's address as behind
// gives it.
func (p phoneTest) secondRelayBehind(t *testing.T, behind func(addr string) string) (*relay.NetworkServer, string, string) {
	t.Helper()
	dir := testhome.Dir(t)
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Tests start picard again on its address, so the port is one the
	// system hands out to nobody by itself meanwhile.
	ln, err := net.Listen("tcp", testport.Local(testport.TCP(t)))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	picard := behind(ln.Addr().String())
	if err := p.m.AddRelay(t.Context(), network.Relay{Address: picard, Pin: s.Pin()}, claim, p.admin); err != nil {
		t.Fatal(err)
	}
	waitFor(t, p.a, "both relays", func() bool { return len(p.a.st.Network.Relays) == 2 && p.a.st.Network.Relays[1].Reached })
	return s, picard, dir
}

// tried waits until Add a phone's first step has an answer for every
// line.
func (p phoneTest) tried(t *testing.T) {
	t.Helper()
	waitFor(t, p.a, "the relay's tunnel to be tried", func() bool {
		add := p.a.st.Network.PhoneAdd
		return add != nil && add.Why == "" && add.Relays[0].Outside.Tone != "" && add.Relays[0].Here.Tone != ""
	})
}

// The whole of Add a phone against a real relay: the relay's WireGuard
// key goes in a roster version of its own, its tunnel is tried, the
// phone gets a version after it, its code opens the tunnel, the page
// goes on by itself within two seconds of the handshake, and after Done
// the key is in the secrets and nowhere else: in no file, no log line,
// and nothing printed of the program's state.
func TestAddAPhone(t *testing.T) {
	p := startPhoneTest(t, false)
	a := p.a
	before := a.st.Network.Roster
	a.handle(NetworkPhoneAdd{})
	p.tried(t)
	add := a.st.Network.PhoneAdd
	if got := add.Relays[0].Here; got.Text != "127.0.0.1 answers from this Wi-Fi." || got.Tone != "good" {
		t.Fatalf("from here: %+v", got)
	}
	if got := add.Relays[0].Outside; !strings.Contains(got.Text, "Try it on mobile data after.") {
		t.Fatalf("from outside, with one relay: %+v", got)
	}
	waitFor(t, a, "the roster with the relay's WireGuard", func() bool { return a.st.Network.Roster == before+1 })
	if r := a.net.roster; len(r.WireGuardRelays()) != 1 || len(r.Phones) != 0 {
		t.Fatalf("version %d has %d relays with WireGuard and %d phones", r.Version, len(r.WireGuardRelays()), len(r.Phones))
	}

	a.handle(NetworkPhoneNext{Step: 0, Name: "  "})
	if n := a.st.Network; n.Form != "phone" || !strings.Contains(n.Problem, "name") {
		t.Fatalf("a phone with no name: %q on %q", n.Problem, n.Form)
	}
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	if v := a.st.Network.Roster; v != before+2 {
		t.Fatalf("the phone is in version %d, want %d", v, before+2)
	}
	code := a.st.Network.PhoneAdd.Code
	conf, err := wgphone.Parse(code.Text.Text())
	if err != nil {
		t.Fatal(err)
	}
	if code.Tunnel != "127-0-0-1" || code.Reached {
		t.Fatalf("the code is for the tunnel %q, reached %v", code.Tunnel, code.Reached)
	}
	text := code.Text.Text()
	ph, err := wgphone.Up(text)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := ph.AwaitHandshake(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	shook := time.Now()
	waitFor(t, a, "the tick", func() bool { c := a.st.Network.PhoneAdd; return c.Step == 1 && c.Code.Reached })
	waitFor(t, a, "the page to go on by itself", func() bool { return a.st.Network.PhoneAdd.Step == 2 })
	if took := time.Since(shook); took > 3*time.Second {
		t.Fatalf("the page went on %v after the handshake", took)
	}
	if c := a.st.Network.PhoneAdd.Code; !c.Start || c.Text.Text() != "http://10.98.99.1" {
		t.Fatalf("the last step shows %+v", c)
	}
	a.handle(NetworkPhoneNext{Step: 1})
	if s := a.st.Network.PhoneAdd.Step; s != 2 {
		t.Fatalf("a late Next on step 1 moved the page to %d", s)
	}

	items := p.phoneItems(t)
	if len(items) != 1 || items[0].Phone != a.net.roster.Phones[0].ID {
		t.Fatalf("the secrets hold the phone keys %+v", items)
	}
	key, err := a.secrets.Secret(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "PrivateKey = "+key+"\n") || conf.Address != a.net.roster.Phones[0].Addr {
		t.Fatal("the code holds another key or address than the secrets and the roster")
	}
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		t.Fatal(err)
	}
	holds := func(s string) bool {
		return strings.Contains(s, key) || strings.Contains(s, string(raw)) || strings.Contains(strings.ToLower(s), hex.EncodeToString(raw))
	}
	for _, printed := range []string{fmt.Sprintf("%v", a.st), fmt.Sprintf("%+v", a.st.Network.PhoneAdd), fmt.Sprintf("%#v", a.st.Network),
		fmt.Sprintf("%+v %#v", a.net.adding, a.net.adding)} {
		if holds(printed) {
			t.Fatal("the program's state, printed, says the phone's key")
		}
	}

	a.handle(NetworkPhoneDone{})
	if a.st.Network.PhoneAdd != nil || a.net.adding != nil {
		t.Fatal("Add a phone is still there after Done")
	}
	if ps := a.st.Network.Phones; len(ps) != 1 || ps[0].Name != "pixel" || !ps[0].Here {
		t.Fatalf("the phones are %+v", ps)
	}
	// Everything kakel and the relay wrote, the secrets among it.
	files := 0
	for _, root := range []string{p.home, a.networkAt, p.dir, p.m.Dir} {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			files++
			if holds(string(b)) {
				t.Errorf("%s holds the phone's key", path)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if files < 5 {
		t.Fatalf("only %d files looked through", files)
	}
	if holds(p.said.String()) {
		t.Fatal("the Window Log says the phone's key")
	}

	// The key is shown, copied, typed and edited nowhere.
	id := items[0].ID
	a.handle(CopySecret{ID: id})
	a.handle(TypeSecret{ID: id, Into: "p1"})
	a.handle(EditSecret{ID: id})
	a.handle(RevealSecret{ID: id})
	if len(a.st.Asks) != 0 || len(a.secretEditing) != 0 || holds(fmt.Sprintf("%+v", a.st.Notices)) {
		t.Fatal("a phone's key got out of the secrets")
	}
}

// A second relay that stops before the phone is added: nothing is
// signed, the key goes out of the secrets again, and what is said names
// the relay and why.
func TestAddAPhoneNeedsEveryRelay(t *testing.T) {
	p := startPhoneTest(t, false)
	a := p.a
	s, picard, _ := p.secondRelay(t)
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the first step", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.Why == "" && add.Relays[0].Here.Tone != ""
	})
	if says := a.st.Network.PhoneAdd.Relays[1].Says.Text; !strings.Contains(says, "-wireguard-listen") {
		t.Fatalf("a relay without WireGuard says %q", says)
	}
	version := a.st.Network.Roster
	_ = s.Close()
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the refusal", func() bool { return a.st.Network.Form == "phone" && a.st.Network.Problem != "" })
	if why := a.st.Network.Problem; !strings.Contains(why, picard) || !strings.Contains(why, "ouldn't add pixel") {
		t.Fatalf("the problem doesn't say which relay: %q", why)
	}
	if !p.said.has("ouldn't add pixel") {
		t.Fatal("the problem is not in the Window Log")
	}
	if n := a.st.Network; n.Roster != version || len(n.Phones) != 0 || n.PhoneAdd.Step != 0 {
		t.Fatalf("a half-made phone: version %d, from %d, phones %+v", n.Roster, version, n.Phones)
	}
	if items := p.phoneItems(t); len(items) != 0 {
		t.Fatalf("the secrets still hold %+v", items)
	}
}

// has reports whether the log says text.
func (l *syncLog) has(text string) bool { return strings.Contains(l.String(), text) }

// A relay whose own address phones can't reach: no code until a public
// name is given, and another private one is refused.
func TestAddAPhoneAsksForAPublicName(t *testing.T) {
	was := network.LookupHost
	network.LookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "nas.example.net" {
			return []netip.Addr{netip.MustParseAddr("192.168.1.5")}, nil
		}
		if host == "hoem.example.net" {
			return nil, errors.New("no such name")
		}
		return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
	}
	p := startPhoneTest(t, true)
	t.Cleanup(func() { network.LookupHost = was })
	a := p.a
	before := a.st.Network.Roster
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the question for a public name", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.Relays[0].AskHost
	})
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	if n := a.st.Network; n.PhoneAdd.Step != 0 || !strings.Contains(n.Problem, "public name") || n.Roster != before {
		t.Fatalf("a code without a public name: %+v", n.PhoneAdd)
	}
	for _, bad := range []string{"", "100.101.102.103", "nas.example.net", "hoem.example.net", "not a name"} {
		seen := a.st.Network.PhoneAdd.Relays[0].HostProblems
		a.handle(NetworkPhoneHost{Relay: p.addr, Host: bad})
		waitFor(t, a, "a word against "+bad, func() bool { return a.st.Network.PhoneAdd.Relays[0].HostProblems > seen })
	}
	a.handle(NetworkPhoneHost{Relay: p.addr, Host: " https://home.example.net:7443/ "})
	waitFor(t, a, "the relay's key in the network", func() bool { return a.st.Network.PhoneAdd.Why == "" })
	if wg := a.net.roster.Relays[0].WireGuard; wg.Host != "home.example.net" || a.net.roster.Version != before+1 {
		t.Fatalf("the roster has the relay's WireGuard at %q, in version %d", wg.Host, a.net.roster.Version)
	}
	if says := a.st.Network.PhoneAdd.Relays[0].HostSays; !strings.Contains(says, "at home.example.net.") || !strings.Contains(says, "The port you typed, 7443, isn't used") {
		t.Fatalf("with the name given, it says %q", says)
	}
	// Typed wrong all the same, the name is there to change: opened again,
	// the page shows it, refuses one with no address, and takes another in
	// a version of its own.
	a.handle(NetworkPhoneDone{})
	a.handle(NetworkPhoneAdd{})
	if rl := a.st.Network.PhoneAdd.Relays[0]; !rl.AskHost || rl.Host != "home.example.net" || rl.HostWaits == "" {
		t.Fatalf("while the relay is asked, its name is %+v", rl)
	}
	waitFor(t, a, "the relay to answer", func() bool { return a.st.Network.PhoneAdd.Relays[0].HostWaits == "" })
	a.handle(NetworkPhoneHost{Relay: p.addr, Host: "hoem.example.net"})
	waitFor(t, a, "the refusal", func() bool {
		return strings.HasPrefix(a.st.Network.PhoneAdd.Relays[0].HostProblem, "hoem.example.net has no address: check the name")
	})
	if v := a.net.roster.Version; v != before+1 {
		t.Fatalf("a name with no address is in version %d", v)
	}
	a.handle(NetworkPhoneHost{Relay: p.addr, Host: "house.example.net"})
	waitFor(t, a, "the new name in the network", func() bool {
		return strings.Contains(a.st.Network.PhoneAdd.Relays[0].HostSays, "at house.example.net.")
	})
	if wg := a.net.roster.Relays[0].WireGuard; wg.Host != "house.example.net" || a.net.roster.Version != before+2 {
		t.Fatalf("the roster has the relay's WireGuard at %q, in version %d", wg.Host, a.net.roster.Version)
	}
	// Use it and then at once Try again: the lookup's answer is about a
	// relay being asked anew, and signs nothing.
	a.handle(NetworkPhoneHost{Relay: p.addr, Host: "other.example.net"})
	a.handle(NetworkPhoneTry{})
	waitFor(t, a, "the relay to answer again", func() bool { add := a.st.Network.PhoneAdd; return add.Why == "" && add.Relays[0].Here.Tone != "" })
	if wg := a.net.roster.Relays[0].WireGuard; wg.Host != "house.example.net" || len(wg.Key) != 32 || a.net.roster.Version != before+2 {
		t.Fatalf("after Try again, the roster has %+v, in version %d", wg, a.net.roster.Version)
	}
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	if text := a.st.Network.PhoneAdd.Code.Text.Text(); !strings.Contains(text, "\nEndpoint = house.example.net:") {
		t.Fatal("the code doesn't hold the public name")
	}
	// The Settings pane closed, the code goes with it.
	a.phonePaneClosed(KindSettings)
	if a.st.Network.PhoneAdd != nil {
		t.Fatal("the code waits for the pane to open again")
	}
}

// Add to the network, on a relay's row, does the same with no phone.
func TestAddARelaysWireGuardFromItsRow(t *testing.T) {
	p := startPhoneTest(t, false)
	a := p.a
	waitFor(t, a, "the relay to say it runs WireGuard", func() bool { return a.st.Network.Relays[0].WireGuard == NetWGWaits })
	before := a.st.Network.Roster
	a.handle(NetworkRelayWireGuard{Relay: p.addr})
	waitFor(t, a, "the relay's WireGuard in the network", func() bool { return a.st.Network.Relays[0].WireGuard == NetWGIn })
	if v := a.st.Network.Roster; v != before+1 {
		t.Fatalf("version %d, want %d", v, before+1)
	}
}

// A server kakel lists the phones, and adds none.
func TestAServerOnlyListsPhones(t *testing.T) {
	p := startPhoneTest(t, false)
	srv := netApp(t)
	p.joined(t, srv, network.RoleServer, p.a)
	p.a.handle(NetworkPhoneAdd{})
	waitAll(t, "the first step", func() bool { add := p.a.st.Network.PhoneAdd; return add != nil && add.Why == "" }, p.a, srv)
	p.a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitAll(t, "the server to list the phone, by name", func() bool {
		ps := srv.st.Network.Phones
		return len(ps) == 1 && ps[0].Name == "pixel" && !ps[0].Here
	}, p.a, srv)
	srv.handle(NetworkPhoneAdd{})
	if srv.st.Network.PhoneAdd != nil || srv.st.Network.Admin {
		t.Fatal("a server adds a phone")
	}
}
