package app

import (
	"context"
	"crypto/sha256"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// cutProxy stands before a relay, and can be cut: every connection
// dropped and new ones refused, until it is mended.
type cutProxy struct {
	ln net.Listener
	to string

	mu    sync.Mutex
	conns []net.Conn
	cut   bool
	// before, when set, is asked before each chunk the relay answers goes
	// on: it may cut the proxy, and the chunk is lost.
	before func()
}

func newCutProxy(t *testing.T, to string) *cutProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &cutProxy{ln: ln, to: to}
	go p.serve()
	t.Cleanup(func() { _ = ln.Close(); p.setCut(true) })
	return p
}

func (p *cutProxy) serve() {
	for {
		in, err := p.ln.Accept()
		if err != nil {
			return
		}
		out, err := net.Dial("tcp", p.to)
		p.mu.Lock()
		if p.cut || err != nil {
			p.mu.Unlock()
			_ = in.Close()
			if err == nil {
				_ = out.Close()
			}
			continue
		}
		p.conns = append(p.conns, in, out)
		p.mu.Unlock()
		go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
		go func() {
			defer func() { _ = in.Close() }()
			b := make([]byte, 64<<10)
			for {
				n, err := out.Read(b)
				if err != nil {
					return
				}
				p.mu.Lock()
				before := p.before
				p.mu.Unlock()
				if before != nil {
					before()
				}
				if _, err := in.Write(b[:n]); err != nil {
					return
				}
			}
		}()
	}
}

func (p *cutProxy) setCut(cut bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cut = cut
	if cut {
		for _, c := range p.conns {
			_ = c.Close()
		}
		p.conns = nil
	}
}

func (p *cutProxy) setBefore(do func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.before = do
}

// cutPhone is Add a phone's test with Home behind a cutProxy and picard
// beside it, the first step's tests done.
type cutPhone struct {
	phoneTest
	proxy  *cutProxy
	picard string
	// homePin and picardPin are the relays' certificates.
	homePin, picardPin []byte
	// picardSrv is picard's server, and picardDir its folder.
	picardSrv *relay.NetworkServer
	picardDir string
}

func startCutPhone(t *testing.T) cutPhone {
	t.Helper()
	c := cutPhone{}
	c.phoneTest = startPhoneTestBehind(t, false, func(addr string) string {
		c.proxy = newCutProxy(t, addr)
		return c.proxy.ln.Addr().String()
	})
	s, picard, dir := c.secondRelay(t)
	c.picard, c.homePin, c.picardPin = picard, c.srv.Pin(), s.Pin()
	c.picardSrv, c.picardDir = s, dir
	c.a.handle(NetworkPhoneAdd{})
	waitFor(t, c.a, "the first step", func() bool {
		add := c.a.st.Network.PhoneAdd
		return add != nil && add.Why == "" && add.Relays[0].Here.Tone != ""
	})
	return c
}

// phonesOn are how many phones the relay at addr has in its newest
// version.
func (c cutPhone) phonesOn(addr string, pin []byte) int {
	if r := c.rosterOn(addr, pin); r != nil {
		return len(r.Phones)
	}
	return -1
}

// rosterOn is the newest version the relay at addr has, asked past the
// proxy, with the test's own kakel's key, nil when it can't be asked.
func (c cutPhone) rosterOn(addr string, pin []byte) *network.Roster {
	cl := &relay.NetworkClient{Addr: addr, Pin: slices.Clone(pin), Key: c.m.Keys.Device}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ps, err := cl.Rosters(ctx, 0)
	if err != nil || len(ps.Rosters) == 0 {
		return nil
	}
	newest := ps.Rosters[len(ps.Rosters)-1]
	hash := sha256.Sum256(newest.Data)
	r, err := network.Trust(newest, hash[:])
	if err != nil {
		return nil
	}
	return r
}

func (c cutPhone) onHome() int   { return c.phonesOn(c.proxy.to, c.homePin) }
func (c cutPhone) onPicard() int { return c.phonesOn(c.picard, c.picardPin) }

// whenSigned runs do once, as Home has taken the version with the phone,
// and before its answer goes on.
func (c cutPhone) whenSigned(do func()) {
	var once sync.Once
	c.proxy.setBefore(func() {
		if c.onHome() == 1 {
			once.Do(do)
		}
	})
}

// The connection to Home drops after it took the version with the phone,
// and before it said so: nobody knows yet whether the phone is in the
// network, so its key stays, and the page says so. As Home comes back the
// phone goes off both relays, and then its key, whether kakel ran all the
// while or was started again, its secrets locked.
func TestAPhoneCutOffWhileAddingIsCleanedUpLater(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "started again"}[restart], func(t *testing.T) {
			c := startCutPhone(t)
			a := c.a
			c.whenSigned(func() { c.proxy.setCut(true) })
			a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
			waitFor(t, a, "the problem", func() bool { return a.st.Network.Form == "phone" && a.st.Network.Problem != "" })
			c.proxy.setBefore(nil)
			if why := a.st.Network.Problem; !strings.Contains(why, "ouldn't add pixel") || !strings.Contains(why, "It may still be in the network. kakel keeps its key") {
				t.Fatalf("it says %q", why)
			}
			if !c.said.has("It may still be in the network") {
				t.Fatal("that is not in the Window Log")
			}
			if n := c.onHome(); n != 1 {
				t.Fatalf("Home has %d phones: the cut came at another moment", n)
			}
			if items := c.phoneItems(t); len(items) != 1 {
				t.Fatalf("the secrets hold %+v, not the key that may be in use", items)
			}
			a.handle(NetworkPhoneDone{})
			if restart {
				// Another program on the same folders.
				b := newApp(a.c, a.shells)
				a.net.stop()
				ctx, cancel := context.WithCancel(t.Context())
				t.Cleanup(cancel)
				b.ctx, b.secretsAt, b.networkAt = ctx, a.secretsAt, a.networkAt
				b.loadNetwork()
				c.proxy.setCut(false)
				waitFor(t, b, "both relays again", func() bool {
					rls := b.st.Network.Relays
					return len(rls) == 2 && rls[0].Reached && rls[1].Reached && len(b.st.Network.Phones) == 1
				})
				if p := b.st.Network.Phones[0]; !p.CutShort {
					t.Fatalf("the list of phones doesn't say its adding was cut short: %+v", p)
				}
				if len(b.st.Asks) != 0 || c.onHome() != 1 {
					t.Fatal("with the secrets locked, the clean-up asked for something, or did something")
				}
				c.phoneTest.a, a = b, b
				b.handle(UnlockSecrets{})
			} else {
				c.proxy.setCut(false)
				a.netWake()
			}
			waitFor(t, a, "the key out of the secrets", func() bool {
				items, err := a.secrets.Items()
				return err == nil && !slices.ContainsFunc(items, func(it secrets.Item) bool { return it.Kind == secrets.PhoneKey })
			})
			if h, p := c.onHome(), c.onPicard(); h != 0 || p != 0 {
				t.Fatalf("the key is gone with %d phones on Home and %d on picard", h, p)
			}
			waitFor(t, a, "no phone in the list", func() bool { return len(a.st.Network.Phones) == 0 })
			if left, err := a.net.m.PhonesAdding(); err != nil || len(left) != 0 {
				t.Fatalf("still noted: %+v, %v", left, err)
			}
		})
	}
}

// Add a phone closed while the phone is being added, before its code
// shows: the phone goes off again, with its key, and no code shows.
func TestAddAPhoneClosedWhileAdding(t *testing.T) {
	c := startCutPhone(t)
	a := c.a
	signed, on := make(chan struct{}), make(chan struct{})
	c.whenSigned(func() { close(signed); <-on })
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	isSigned := func() bool {
		select {
		case <-signed:
			return true
		default:
			return false
		}
	}
	waitFor(t, a, "the phone signed", isSigned)
	a.phonePaneClosed(KindSettings)
	close(on)
	waitFor(t, a, "the word that it was not added", func() bool { return c.said.has("Add a phone was closed, so pixel was not added") })
	c.proxy.setBefore(nil)
	if h, p := c.onHome(), c.onPicard(); h != 0 || p != 0 {
		t.Fatalf("%d phones on Home and %d on picard", h, p)
	}
	if items := c.phoneItems(t); len(items) != 0 || a.st.Network.PhoneAdd != nil || len(a.st.Network.Phones) != 0 {
		t.Fatalf("left over: %+v, %+v", items, a.st.Network.Phones)
	}
}

// The same with the connection cut as well: what is wrong shows as any
// other failure does, with the page gone, and the key stays for now.
func TestAddAPhoneClosedAndCutOff(t *testing.T) {
	c := startCutPhone(t)
	a := c.a
	signed, on := make(chan struct{}), make(chan struct{})
	c.whenSigned(func() { close(signed); <-on; c.proxy.setCut(true) })
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the phone signed", func() bool {
		select {
		case <-signed:
			return true
		default:
			return false
		}
	})
	a.handle(NetworkPhoneDone{})
	close(on)
	waitFor(t, a, "the notice", func() bool {
		return slices.ContainsFunc(a.st.Notices, func(n Notice) bool {
			return n.Kind == NoticeFailed && n.Title == "Couldn't add pixel" && strings.Contains(n.Body, "kakel keeps its key")
		})
	})
	c.proxy.setBefore(nil)
	if !c.said.has("Couldn't add pixel") {
		t.Fatal("the notice is not in the Window Log")
	}
	if items := c.phoneItems(t); len(items) != 1 {
		t.Fatalf("the secrets hold %+v", items)
	}
}

// A phone's key alone in the secrets goes as they are next looked at,
// and no other key does: not of a phone in the network, not of another
// network's phone, not another kakel's, not one that doesn't say its
// network or its kakel, not a new one,
// and none while a relay is away.
func TestAPhoneKeyLeftAloneIsCleanedUp(t *testing.T) {
	p := startPhoneTest(t, false)
	a := p.a
	s, _, _ := p.secondRelay(t)
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the first step", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Why == "" })
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	a.handle(NetworkPhoneDone{})

	was := phoneKeyRests
	t.Cleanup(func() { phoneKeyRests = was })
	putBy := func(name, id, of, device string) {
		t.Helper()
		if _, err := a.secrets.Put(secrets.Item{Name: name, Kind: secrets.PhoneKey, Phone: id, Network: of, Device: device}, "x"); err != nil {
			t.Fatal(err)
		}
	}
	put := func(name, id, of string) { t.Helper(); putBy(name, id, of, a.net.info.Device) }
	mine := a.net.info.Network
	// Another kakel with these secrets may have added a phone that no
	// relay shows this one.
	putBy("another kakel's", network.NewID(), mine, network.NewID())
	putBy("says no kakel", network.NewID(), mine, "")
	put("left", network.NewID(), mine)
	put("another network's", network.NewID(), network.NewID())
	put("says no network", network.NewID(), "")
	names := func() []string {
		var out []string
		for _, it := range p.phoneItems(t) {
			out = append(out, it.Name)
		}
		slices.Sort(out)
		return out
	}
	all := []string{"Phone key: pixel", "another kakel's", "another network's", "left", "says no kakel", "says no network"}
	a.phoneSweep()
	if a.net.sweeping || !slices.Equal(names(), all) {
		t.Fatalf("a key made this minute is cleaned up: %q", names())
	}
	phoneKeyRests = 0
	// One of a phone a relay has and this kakel hasn't heard of yet.
	other, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	tablet := network.NewID()
	put("tablet", tablet, mine)
	if _, err := p.m.AddPhone(t.Context(), p.admin, tablet, "tablet", other.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	a.phoneSweep()
	waitFor(t, a, "the key left alone to go", func() bool { return !a.net.sweeping && !slices.Contains(names(), "left") })
	if want := []string{"Phone key: pixel", "another kakel's", "another network's", "says no kakel", "says no network", "tablet"}; !slices.Equal(names(), want) {
		t.Fatalf("the keys are %q, not %q", names(), want)
	}
	waitFor(t, a, "the tablet in the list", func() bool { return len(a.st.Network.Phones) == 2 })

	_ = s.Close()
	put("left", network.NewID(), mine)
	a.phoneSweep()
	waitFor(t, a, "the clean-up to end", func() bool { return !a.net.sweeping })
	if !slices.Contains(names(), "left") {
		t.Fatal("a key went with a relay away")
	}
}

// Two relays with one WireGuard key: neither is signed, as phones tell
// relays apart by it. A relay that can't be signed stops no other.
func TestRelaysWithOneWireGuardKeyAreRefused(t *testing.T) {
	p := startPhoneTest(t, false)
	a := p.a
	s, picard, dir := p.secondRelay(t)
	b, err := os.ReadFile(filepath.Join(p.dir, "wireguard_key"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wireguard_key"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartWireGuard("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	before := a.net.roster.Version
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "both refused", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && strings.Contains(add.Relays[0].Says.Text, "the same WireGuard key as") && strings.Contains(add.Relays[1].Says.Text, "the same WireGuard key as")
	})
	if v := a.net.roster.Version; v != before || a.st.Network.PhoneAdd.Why == "" || !a.st.Network.PhoneAdd.Again {
		t.Fatalf("version %d, from %d: %+v", v, before, a.st.Network.PhoneAdd)
	}

	// Home's port is gone bad; picard, with a key of its own, is signed.
	add := a.net.adding
	home, pic := a.phoneRelayAt(add, p.addr), a.phoneRelayAt(add, picard)
	key, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	home.state, home.why, home.info.Port = phoneUnsigned, "", 0
	pic.state, pic.why, pic.info.Key = phoneUnsigned, "", key.PublicKey().Bytes()
	a.phoneSign(add)
	waitFor(t, a, "one signed and one refused", func() bool { return home.state == phoneRefused && pic.state == phoneIn })
	if v := a.net.roster.Version; v != before+1 || !a.net.roster.Relays[1].WireGuard.LiveWG() {
		t.Fatalf("version %d, from %d", v, before)
	}
}

// What the first step says when a tunnel doesn't answer names the right
// reason, and says nothing of the other relay before its own answer.
func TestPhoneRelayLinesSayWhy(t *testing.T) {
	key := make([]byte, 32)
	rl := func(addr, host string) network.Relay {
		return network.Relay{Address: addr, WireGuard: &network.RelayWG{Key: key, Port: 51820, Host: host}}
	}
	home := &phoneRelay{rl: rl("home.example.net:7443", "home.example.net"), state: phoneIn, info: relay.WireGuardInfo{Port: 51820}}
	picard := &phoneRelay{rl: rl("picard.example.net:7443", ""), state: phoneIn}
	a := &app{}
	a.net.roster = &network.Roster{Relays: []network.Relay{home.rl, picard.rl}}
	add := &phoneAdding{relays: []*phoneRelay{home, picard}}
	lines := func() NetPhoneRelay { return a.phoneRelayLines(add, 0, home, "home") }

	home.outside, home.here = phoneProbe{done: true, tried: true, noName: true}, phoneProbe{done: true, tried: true, noName: true}
	for _, l := range []string{lines().Outside.Text, lines().Here.Text} {
		if !strings.Contains(l, "home.example.net has no address: check the name") || strings.Contains(l, "router") {
			t.Errorf("a name with no address: %q", l)
		}
	}
	// The relay's name is as it is, in the middle of a sentence.
	home.outside, home.here = phoneProbe{done: true, tried: true}, phoneProbe{done: true, tried: true}
	if l := lines().Outside.Text; !strings.HasPrefix(l, "The phone can't get in to home from the internet: ") {
		t.Errorf("no answer from outside: %q", l)
	}
	if l := lines().Here.Text; l != "From this Wi-Fi, home can't be reached by its public name." {
		t.Errorf("no answer from this Wi-Fi: %q", l)
	}
	home.outside = phoneProbe{done: true, away: "picard"}
	if l := lines().Outside.Text; !strings.HasPrefix(l, "Picard can't be reached now, so kakel can't check") {
		t.Errorf("the other relay away: %q", l)
	}
	home.outside = phoneProbe{done: true, alone: true}
	if l := lines().Outside.Text; !strings.HasPrefix(l, "kakel can't check from here") {
		t.Errorf("no other relay: %q", l)
	}
	home.outside, home.here = phoneProbe{done: true, tried: true, ok: true, by: picard.rl.Address}, phoneProbe{done: true, tried: true}
	if l := lines().Here.Text; strings.Contains(l, "will need") {
		t.Errorf("before picard's answer: %q", l)
	}
	picard.here = phoneProbe{done: true, tried: true, ok: true}
	if l := lines().Here.Text; !strings.Contains(l, "will need picard") {
		t.Errorf("after picard's answer: %q", l)
	}
}
