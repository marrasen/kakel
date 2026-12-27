package app

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// noted is what is still to be taken back, here and on disk.
func noted(t *testing.T, a *app) *netmember.PhoneForNote {
	t.Helper()
	here := a.net.phoneFor.note
	kept, err := a.net.m.PhoneFor()
	if err != nil {
		t.Fatal(err)
	}
	if (here == nil) != (kept == nil) {
		t.Fatalf("to take back: %+v here, %+v on disk", here, kept)
	}
	return here
}

// startCutFirst is a phone's first time with Home behind a cutProxy, at
// the name's step, with T3 Code picked and 8080 typed.
func startCutFirst(t *testing.T, picard bool) cutPhone {
	t.Helper()
	c := cutPhone{}
	c.phoneTest = startPhoneTestBehind(t, false, func(addr string) string {
		c.proxy = newCutProxy(t, addr)
		return c.proxy.ln.Addr().String()
	})
	c.homePin = c.srv.Pin()
	if picard {
		s, addr, dir := c.secondRelay(t)
		c.picard, c.picardPin, c.picardSrv, c.picardDir = addr, s.Pin(), s, dir
	}
	c.toName(t)
	return c
}

// addrsOn are how many phone addresses the relay at addr has, -1 when it
// can't be asked.
func (c cutPhone) addrsOn(addr string, pin []byte) int {
	if r := c.rosterOn(addr, pin); r != nil {
		return len(r.PhoneAddrs)
	}
	return -1
}

func (c cutPhone) homeAddrs() int { return c.addrsOn(c.proxy.to, c.homePin) }

// again is another program on a's folders, as after a restart: a runs no
// more, and its secrets are locked.
func again(t *testing.T, a *app) *app {
	t.Helper()
	noRests(t)
	netStops(a)
	return beside(t, a)
}

// netStops has a use its network no more, and what it was in the middle of
// end: a step told to stop may be sending still.
func netStops(a *app) {
	a.net.stop()
	a.net.mu.Lock()
	a.net.mu.Unlock() //nolint:staticcheck // only waited for
}

// noRests has a note read from the disk be taken back with no wait.
func noRests(t *testing.T) {
	was := phoneForRests
	phoneForRests = 0
	t.Cleanup(func() { phoneForRests = was })
}

// beside is another program on a's folders while a runs.
func beside(t *testing.T, a *app) *app {
	t.Helper()
	b := newApp(a.c, a.shells)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	b.ctx, b.secretsAt, b.networkAt = ctx, a.secretsAt, a.networkAt
	b.loadNetwork()
	return b
}

// leaveNoted has Home go away as the phone is added, and the page closed,
// so the addresses are left, and noted.
func (c cutPhone) leaveNoted(t *testing.T) {
	t.Helper()
	a := c.a
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the phone being added", func() bool { return a.net.busy == "Adding pixel to the network…" })
	c.proxy.setCut(true)
	waitFor(t, a, "the trouble", func() bool {
		return a.net.busy == "" && strings.Contains(a.st.Network.Problem, "ouldn't take back yet what the phone was to open")
	})
	a.handle(NetworkPhoneDone{})
	// Closed, it may try to take them back once more. One still trying would
	// reach Home once that is back.
	waitFor(t, a, "no try under way", func() bool { return !a.net.phoneFor.taking })
	if c.homeAddrs() != 2 {
		t.Fatalf("Home has %d addresses", c.homeAddrs())
	}
}

// Home takes the map with the addresses, its answer is lost and it goes
// away, while picard answers with the map before. That picard has none of
// them says nothing of Home: they stay noted, and go from both relays as
// Home comes back.
func TestPicardWithoutTheAddressesDoesNotMeanTheyAreGone(t *testing.T) {
	was := phoneSweepAgain
	phoneSweepAgain = 500 * time.Millisecond
	t.Cleanup(func() { phoneSweepAgain = was })
	c := startCutFirst(t, true)
	a := c.a
	onPicard := func() int { return c.addrsOn(c.picard, c.picardPin) }
	var cut atomic.Bool
	c.proxy.setBefore(func() {
		// Every connection looks for itself, so that none passes the
		// answer on while another is about to cut.
		if c.homeAddrs() == 2 {
			c.proxy.setCut(true)
			cut.Store(true)
		}
	})
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the undo to end", func() bool {
		return cut.Load() && a.net.busy == "" && a.st.Network.Form == "phone" && c.offersT3(t)
	})
	c.proxy.setBefore(nil)
	if h, p := c.homeAddrs(), onPicard(); h != 2 || p != 0 {
		t.Fatalf("%d addresses on Home and %d on picard: the cut came at another moment", h, p)
	}
	if why := a.st.Network.Problem; !strings.Contains(why, "ouldn't take back yet") {
		t.Errorf("the page says %q", why)
	}
	if n := noted(t, a); n == nil || len(n.Addrs) != 2 {
		t.Errorf("to take back: %+v", n)
	}
	a.handle(NetworkPhoneDone{})
	// A sync that heard Home before the cut may end only now, and have it try
	// to take them back once more. That try fails, as Home is away still.
	for _, h := range a.net.relays {
		h.reached = true
	}
	a.phoneForSweep()
	waitFor(t, a, "no try under way", func() bool { return !a.net.phoneFor.taking })
	c.proxy.setCut(false)
	a.netWake()
	// Asked with this kakel's own key, so seldom: a relay lets one key ask ten
	// times a second, and refuses the kakel too when the test asks more.
	var asked time.Time
	waitFor(t, a, "both relays to hold one version without them", func() bool {
		if a.net.phoneFor.note != nil || time.Since(asked) < 500*time.Millisecond {
			return false
		}
		asked = time.Now()
		h, p := c.rosterOn(c.proxy.to, c.homePin), c.rosterOn(c.picard, c.picardPin)
		return h != nil && p != nil && slices.Equal(h.Hash(), p.Hash()) && len(h.PhoneAddrs) == 0
	})
	c.nothingLeft(t)
}

// A relay that can't save makes the late removal fail. It is tried a few
// times, with a pause before each, says nothing on the page, and keeps it
// free to use. Once the relay can save, the addresses go.
func TestAFailedLateRemovalWaits(t *testing.T) {
	needLockedFolders(t)
	was := phoneSweepAgain
	phoneSweepAgain = 500 * time.Millisecond
	t.Cleanup(func() { phoneSweepAgain = was })
	c := startCutFirst(t, false)
	a := c.a
	c.leaveNoted(t)
	lock := func(mode fs.FileMode) {
		_ = filepath.WalkDir(c.dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				return os.Chmod(path, mode)
			}
			return nil
		})
	}
	lock(0o500)
	t.Cleanup(func() { lock(0o700) })
	failed := func() int { return c.said.count("take back what a phone was to open") }
	before := failed()
	c.proxy.setCut(false)
	a.netWake()
	held := false
	waitFor(t, a, "the first try", func() bool { held = held || a.net.busy != ""; return failed() > before })
	start := time.Now()
	for time.Since(start) < 4*time.Second {
		select {
		case f := <-a.events:
			f()
		case <-time.After(10 * time.Millisecond):
		}
		held = held || a.net.busy != ""
	}
	if n := failed() - before; n < 2 || n > 1+phoneSweepTries {
		t.Errorf("tried %d times in four seconds, not between 2 and %d", n, 1+phoneSweepTries)
	}
	if held {
		t.Error("the page was held busy")
	}
	lock(0o700)
	a.netWake()
	go a.netRefresh(a.net.ctx, a.net.m, nil, 0)
	c.nothingLeft(t)
	if c.homeAddrs() != 0 {
		t.Fatalf("Home has %d addresses", c.homeAddrs())
	}
}

// newPhone adds a phone as another kakel with an admin key does.
func (p phoneTest) newPhone(t *testing.T, name string) error {
	t.Helper()
	key, err := netmember.NewWireGuardKey()
	if err != nil {
		return err
	}
	_, err = p.m.AddPhone(t.Context(), p.admin, network.NewID(), name, key.PublicKey().Bytes())
	return err
}

// After the add failed here, the phone is added on another kakel, which
// sees the addresses and asks nothing. They are that phone's now, so this
// kakel leaves them as it starts again, and says so in the Window Log.
func TestALateRemovalLeavesWhatAnotherPhoneUses(t *testing.T) {
	c := startCutFirst(t, false)
	c.leaveNoted(t)
	netStops(c.a)
	c.proxy.setCut(false)
	if err := c.newPhone(t, "pixel"); err != nil {
		t.Fatal(err)
	}
	b := again(t, c.a)
	c.phoneTest.a = b
	b.handle(UnlockSecrets{})
	waitFor(t, b, "the note to be dropped", func() bool { return b.net.reached && b.net.phoneFor.note == nil && !b.net.sweeping })
	if noted(t, b) != nil || c.homeAddrs() != 2 {
		t.Fatalf("Home has %d addresses", c.homeAddrs())
	}
	if !c.said.has("but another phone was since") {
		t.Error("it is not in the Window Log")
	}
}

// An address changed since is somebody's, and stays: here T3 Code's, given
// a name. The other one goes.
func TestALateRemovalLeavesAnAddressChangedSince(t *testing.T) {
	c := startCutFirst(t, false)
	c.leaveNoted(t)
	netStops(c.a)
	c.proxy.setCut(false)
	if err := c.m.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	r, err := c.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	next := slices.Clone(r.PhoneAddrs)
	i := slices.IndexFunc(next, func(pa network.PhoneAddr) bool { return pa.Port == "T3 Code" })
	next[i].Name = "t3.mine.kakel"
	if err := c.m.SetPhoneAddrs(t.Context(), c.admin, r.PhoneAddrs, next); err != nil {
		t.Fatal(err)
	}
	b := again(t, c.a)
	b.handle(UnlockSecrets{})
	waitFor(t, b, "the note to be done with", func() bool { return b.net.reached && b.net.phoneFor.note == nil })
	got := c.rosterOn(c.proxy.to, c.homePin).PhoneAddrs
	if len(got) != 1 || got[0].Name != "t3.mine.kakel" {
		t.Fatalf("Home has %+v", got)
	}
	if !c.said.has("but the address was changed since") {
		t.Error("it is not in the Window Log")
	}
}

// The same holds at once: another kakel adds a phone while this page gives
// the addresses, and the page is closed. That phone uses them, and the
// port, so both stay.
func TestAnUndoAtOnceLeavesWhatAnotherPhoneUses(t *testing.T) {
	c := startCutFirst(t, false)
	a := c.a
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the addresses being given", func() bool { return a.net.busy == "Giving the phone its addresses…" })
	// The kakel's own loop stands still meanwhile: it is this goroutine.
	for end := time.Now().Add(20 * time.Second); c.homeAddrs() != 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Home never had the addresses")
		}
	}
	if err := c.newPhone(t, "tablet"); err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkPhoneDone{})
	waitFor(t, a, "the undo to end", func() bool { return a.net.busy == "" && a.net.phoneFor.note == nil })
	if noted(t, a) != nil || c.homeAddrs() != 2 || c.offersT3(t) {
		t.Fatalf("Home has %d addresses, and this kakel offers %+v", c.homeAddrs(), a.phoneOwnPorts())
	}
	if !c.said.has("but another phone was since") {
		t.Error("it is not in the Window Log")
	}
}

// kakel stops partway: started again, it takes back the port at once, with
// the secrets locked, and the addresses, and the phone, once they are open.
func TestStoppedPartwayItIsTakenBackAtTheNextStart(t *testing.T) {
	for _, at := range []string{"the port is offered", "the addresses are given", "the phone is added"} {
		t.Run(at, func(t *testing.T) {
			c := startCutFirst(t, false)
			a := c.a
			ctx, stop := context.WithCancel(a.ctx)
			t.Cleanup(stop)
			a.ctx = ctx
			// The answer is held back, or the phone is added by the time this
			// looks.
			signed, on := make(chan struct{}), make(chan struct{})
			c.whenSigned(func() { close(signed); <-on })
			a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
			waitFor(t, a, at, func() bool {
				switch own, err := a.net.m.OwnPorts(); at {
				case "the port is offered":
					return err == nil && len(own) == 2
				case "the addresses are given":
					return c.homeAddrs() == 2
				}
				select {
				case <-signed:
					return true
				default:
					return false
				}
			})
			stop()
			c.proxy.setBefore(nil)
			close(on)
			b := again(t, a)
			c.phoneTest.a = b
			waitFor(t, b, "the port to be offered no more", func() bool { return c.offersT3(t) })
			if !b.st.Secrets.Open {
				b.handle(UnlockSecrets{})
			}
			c.nothingLeft(t)
			waitFor(t, b, "no phone", func() bool { return len(b.net.roster.Phones) == 0 && c.onHome() == 0 })
			if c.homeAddrs() != 0 {
				t.Fatalf("Home has %d addresses", c.homeAddrs())
			}
		})
	}
}

// A port typed that this kakel offers already isn't the page's, and stays.
func TestAPortOfferedBeforeStays(t *testing.T) {
	c := startCutFirst(t, false)
	a := c.a
	a.handle(NetworkPhoneForBack{})
	a.handle(NetworkPhoneFor{Other: "3773"})
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the addresses being given", func() bool { return a.net.busy == "Giving the phone its addresses…" })
	a.handle(NetworkPhoneDone{})
	waitFor(t, a, "the undo to end", func() bool { return a.net.busy == "" && a.net.phoneFor.note == nil })
	c.nothingLeft(t)
}

// A note that can't be read is said once, logged and set aside.
func TestADamagedNoteIsSaidOnce(t *testing.T) {
	p := startPhoneTest(t, false)
	path := filepath.Join(p.a.net.m.Dir, "phone-for.json")
	if err := os.WriteFile(path, []byte(`{"addrs":[{"addr":`), 0o600); err != nil {
		t.Fatal(err)
	}
	const title = "Check what your phones can open"
	b := again(t, p.a)
	if !failedNotice(b, title) || !p.said.has(title) || !p.said.has("phone-for.json can't be read") {
		t.Fatalf("it is not said and logged: %+v", b.st.Notices)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Fatalf("it is not set aside: %v", err)
	}
	if n := again(t, b); failedNotice(n, title) {
		t.Fatal("it is said again at the next start")
	}
}

// Another change of the addresses comes between, as one that waits for
// the secrets: the page says why it stopped, and takes its port back.
func TestAnotherAddressChangeIsGivenAsTheReason(t *testing.T) {
	c := startCutFirst(t, false)
	a := c.a
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the port being offered", func() bool { return a.net.busy == "Sharing port 8080 with your computers…" })
	a.net.phoneMap.change = &phoneMapChange{form: NetFormAddrs, busy: "Adding the address…"}
	waitFor(t, a, "the undo to end", func() bool { return a.net.busy == "" && a.net.phoneFor.note == nil })
	const why = "nother change of what phones can open is under way"
	if n := a.st.Network; n.Form != "phone" || !strings.Contains(n.Problem, why) || !c.said.has(why) {
		t.Fatalf("the page says %q on %q", n.Problem, n.Form)
	}
	if !c.offersT3(t) {
		t.Fatalf("still offered: %+v", a.phoneOwnPorts())
	}
	a.net.phoneMap.change = nil
}

// What an earlier page left goes before the next phone is added, even
// with nothing picked for it: else it would open that.
func TestTheNextPhoneDoesNotOpenWhatWasLeft(t *testing.T) {
	c := startCutFirst(t, false)
	a := c.a
	c.leaveNoted(t)
	a.handle(NetworkPhoneAdd{})
	c.proxy.setCut(false)
	a.netWake()
	waitFor(t, a, "Home again", func() bool { return a.net.relays[c.addr].reached })
	a.handle(NetworkPhoneTry{})
	waitFor(t, a, "the first step", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.For != nil && add.Why == "" && a.net.busy == ""
	})
	a.handle(NetworkPhoneFor{})
	waitFor(t, a, "no phone left of the first try", func() bool { return a.net.busy == "" && !a.net.sweeping && len(a.net.phonesStarted) == 0 })
	a.handle(NetworkPhoneNext{Step: 0, Name: "tablet"})
	waitFor(t, a, "the first code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	if noted(t, a) != nil || c.homeAddrs() != 0 || c.onHome() != 1 {
		t.Fatalf("Home has %d addresses and %d phones", c.homeAddrs(), c.onHome())
	}
}

// offers8080 reports whether a offers port 8080.
func offers8080(t *testing.T, a *app) bool {
	t.Helper()
	own, err := a.net.m.OwnPorts()
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(own, func(p netmember.Port) bool { return p.Name == "Port 8080" })
}

// stoppedOnceOffered has kakel stop as the port is offered, before any
// address is given, so the note says the port alone.
func (c cutPhone) stoppedOnceOffered(t *testing.T) {
	t.Helper()
	a := c.a
	ctx, stop := context.WithCancel(a.ctx)
	t.Cleanup(stop)
	a.ctx = ctx
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the port being offered", func() bool { return a.net.busy == "Sharing port 8080 with your computers…" })
	// The kakel's own loop stands still meanwhile, so it goes no further.
	for end := time.Now().Add(20 * time.Second); !offers8080(t, a); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the port was never offered")
		}
	}
	stop()
	if kept, err := a.net.m.PhoneFor(); err != nil || kept == nil || kept.Offer == nil || len(kept.Addrs) != 0 {
		t.Fatalf("the note is %+v, %v", kept, err)
	}
}

// A phone added elsewhere since doesn't keep a port no address leads to:
// nobody can use it.
func TestAPortNoPhoneReachesIsTakenBackAlthoughAnotherPhoneCame(t *testing.T) {
	c := startCutFirst(t, false)
	c.stoppedOnceOffered(t)
	if err := c.newPhone(t, "tablet"); err != nil {
		t.Fatal(err)
	}
	b := again(t, c.a)
	waitFor(t, b, "the note to be done with", func() bool { return b.net.phoneFor.note == nil })
	if offers8080(t, b) {
		t.Error("the port is still offered")
	}
	if c.said.has("still reach") || c.said.has("still offers") {
		t.Error("the Window Log says phones use it")
	}
}

// An address somebody gave the noted port since keeps the port, although
// the note has none for it.
func TestAPortGivenAnAddressSinceStays(t *testing.T) {
	c := startCutFirst(t, false)
	port := netmember.Port{Name: "Port 8080", Addr: "127.0.0.1:8080"}
	next, err := c.a.phoneForMap([]NetPhonePick{{Kakel: c.a.net.info.Device, Port: port.Name}}, &port)
	if err != nil {
		t.Fatal(err)
	}
	c.stoppedOnceOffered(t)
	if err := c.m.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.m.SetPhoneAddrs(t.Context(), c.admin, nil, next.made); err != nil {
		t.Fatal(err)
	}
	b := again(t, c.a)
	waitFor(t, b, "the note to be done with", func() bool { return b.net.phoneFor.note == nil })
	if !offers8080(t, b) || c.homeAddrs() != 1 {
		t.Errorf("Home has %d addresses, and the port is offered: %v", c.homeAddrs(), offers8080(t, b))
	}
	if !c.said.has("still offers Port 8080") {
		t.Error("it is not in the Window Log")
	}
}

// Started with no relay to reach, kakel can't tell whether another phone
// uses the port by now. So opening the secrets takes nothing back, and
// the phone added elsewhere keeps its port.
func TestNothingIsTakenBackWhileNoRelayAnswers(t *testing.T) {
	c := startCutFirst(t, false)
	a := c.a
	ctx, stop := context.WithCancel(a.ctx)
	t.Cleanup(stop)
	a.ctx = ctx
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the addresses given", func() bool { return c.homeAddrs() == 2 })
	stop()
	if err := c.newPhone(t, "tablet"); err != nil {
		t.Fatal(err)
	}
	c.proxy.setCut(true)
	b := again(t, a)
	b.handle(UnlockSecrets{})
	waitFor(t, b, "the secrets open", func() bool { return b.st.Secrets.Open })
	if b.net.phoneFor.taking || !offers8080(t, b) || noted(t, b) == nil {
		t.Fatalf("taken back with no relay reached: taking %v, offered %v", b.net.phoneFor.taking, offers8080(t, b))
	}
	c.proxy.setCut(false)
	b.netWake()
	waitFor(t, b, "the note to be done with", func() bool { return b.net.phoneFor.note == nil })
	if !offers8080(t, b) || c.homeAddrs() != 2 {
		t.Fatalf("Home has %d addresses, and the port is offered: %v", c.homeAddrs(), offers8080(t, b))
	}
}

// A second kakel on this computer, started while the first adds a phone,
// leaves what that one notes alone, and has nothing to take back once the
// phone is added.
func TestASecondKakelLeavesThePhoneBeingAddedAlone(t *testing.T) {
	c := startCutFirst(t, false)
	a := c.a
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the port being offered", func() bool { return a.net.busy == "Sharing port 8080 with your computers…" })
	b := beside(t, a)
	if b.net.phoneFor.note == nil {
		t.Fatal("the second kakel read no note")
	}
	waitAll(t, "the first code, and the second kakel at the relay", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.Step == 1 && b.netSynced1()
	}, a, b)
	b.phoneForSweep()
	if !offers8080(t, a) || c.homeAddrs() != 2 || c.onHome() != 1 {
		t.Fatalf("Home has %d addresses and %d phones, and the port is offered: %v", c.homeAddrs(), c.onHome(), offers8080(t, a))
	}
	if b.net.phoneFor.note != nil || noted(t, a) != nil {
		t.Error("something is still noted")
	}
}

// What kakel left as it stopped has the port the next phone is to open
// too: it is taken back, offered again, and the phone is added.
func TestTheNextPhoneOpensThePortThatWasLeft(t *testing.T) {
	c := startCutFirst(t, false)
	c.stoppedOnceOffered(t)
	b := again(t, c.a)
	phoneForRests = time.Hour
	b.handle(ShowSettings{Tab: SettingsTabNetwork})
	waitFor(t, b, "Home", func() bool { return b.net.reached })
	b.handle(NetworkPhoneAdd{})
	waitFor(t, b, "what the phone is for", func() bool {
		add := b.st.Network.PhoneAdd
		return add != nil && add.For != nil && add.Why == "" && b.net.busy == ""
	})
	b.handle(NetworkPhoneFor{Picked: []NetPhonePick{{Kakel: b.net.info.Device, Port: "Port 8080"}}})
	waitFor(t, b, "the name's step", func() bool {
		add := b.st.Network.PhoneAdd
		return add.For == nil && add.Why == "" && b.net.busy == "" && add.Relays[0].Here.Tone != ""
	})
	if noted(t, b) == nil {
		t.Fatal("what was left went by itself: nothing is tested")
	}
	b.handle(NetworkPhoneNext{Step: 0, Name: "tablet"})
	waitFor(t, b, "the first code, or trouble", func() bool { return b.st.Network.PhoneAdd.Step == 1 || b.st.Network.Problem != "" })
	if why := b.st.Network.Problem; why != "" {
		t.Fatalf("the page says %q", why)
	}
	if !offers8080(t, b) || c.homeAddrs() != 1 || noted(t, b) != nil {
		t.Fatalf("Home has %d addresses, and the port is offered: %v", c.homeAddrs(), offers8080(t, b))
	}
}

// A second kakel that read the note before the addresses were in it takes
// back all of it, once the first has stopped: it goes by the disk, not by
// what it read then.
func TestASecondKakelTakesBackWhatTheNoteSaysByNow(t *testing.T) {
	c := startCutFirst(t, false)
	a := c.a
	ctx, stop := context.WithCancel(a.ctx)
	t.Cleanup(stop)
	a.ctx = ctx
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the port being offered", func() bool { return a.net.busy == "Sharing port 8080 with your computers…" })
	b := beside(t, a)
	if n := b.net.phoneFor.note; n == nil || len(n.Addrs) != 0 {
		t.Fatalf("the second kakel read %+v", n)
	}
	waitFor(t, a, "the addresses given", func() bool { return c.homeAddrs() == 2 })
	stop()
	a.net.stop()
	noRests(t)
	b.handle(UnlockSecrets{})
	waitFor(t, b, "the note to be done with", func() bool { return b.net.phoneFor.note == nil })
	if offers8080(t, b) || c.homeAddrs() != 0 {
		t.Fatalf("Home has %d addresses, and the port is offered: %v", c.homeAddrs(), offers8080(t, b))
	}
}

// A take-back that a hub kept waiting until it was given up on is tried
// again with the next sync that gets through, the full one with that hub
// that follows (Turns.OnLeft), and not a minute later, which would leave
// the addresses open all that while (#620).
func TestATakeBackAHubKeptWaitingIsTriedAgainAtItsSync(t *testing.T) {
	c := startCutFirst(t, false)
	a := c.a
	ctx, stop := context.WithCancel(a.ctx)
	t.Cleanup(stop)
	a.ctx = ctx
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the port being offered", func() bool { return a.net.busy == "Sharing port 8080 with your computers…" })
	b := beside(t, a)
	waitFor(t, a, "the addresses given", func() bool { return c.homeAddrs() == 2 })
	stop()
	a.net.stop()
	noRests(t)
	// The first take-back of the addresses, with the secrets open, is given
	// up on as one the hub kept waiting is.
	var tries atomic.Int32
	was := phoneForOff
	t.Cleanup(func() { phoneForOff = was })
	phoneForOff = func(m *netmember.Member, ctx context.Context, admin ed25519.PrivateKey, n netmember.PhoneForNote) (netmember.PhoneForFound, error) {
		if admin == nil {
			return was(m, ctx, admin, n)
		}
		if tries.Add(1) == 1 {
			return netmember.PhoneForFound{}, fmt.Errorf("Home, the hub, can't be asked: %w", netmember.ErrKeptWaiting)
		}
		return was(m, ctx, admin, n)
	}
	// Every hub answers, so the take-back is whole when it is tried.
	waitFor(t, b, "Home reached and synced", func() bool {
		h := b.net.relays[c.proxy.ln.Addr().String()]
		return h != nil && h.reached && h.synced
	})
	b.handle(UnlockSecrets{})
	waitFor(t, b, "the take-back to be given up on", func() bool { return b.net.phoneFor.failed > 0 })
	if c.homeAddrs() != 2 {
		t.Fatalf("Home has %d addresses", c.homeAddrs())
	}
	// As Turns.OnLeft has it, as it gives up on a hub.
	b.netLeftBehind(c.proxy.ln.Addr().String())
	waitFor(t, b, "the note to be done with", func() bool { return b.net.phoneFor.note == nil })
	if offers8080(t, b) || c.homeAddrs() != 0 || tries.Load() != 2 {
		t.Fatalf("Home has %d addresses, the port is offered: %v, tried %d times", c.homeAddrs(), offers8080(t, b), tries.Load())
	}
}
