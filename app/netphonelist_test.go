package app

import (
	"bytes"
	"encoding/base64"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// listTest is a kakel with Settings › Network open, two relays running
// WireGuard, and the phone pixel, whose code for picard was skipped.
type listTest struct {
	phoneTest
	picard string
	// dir2 is picard's folder, and srv2 its server.
	dir2 string
	srv2 *relay.NetworkServer
	// homeConf is pixel's code for Home, and id its ID.
	homeConf, id string
}

func startListTest(t *testing.T) listTest {
	t.Helper()
	l := listTest{phoneTest: startPhoneTest(t, false)}
	l.srv2, l.picard, l.dir2 = l.secondRelay(t)
	if _, err := l.srv2.StartWireGuard("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	a := l.a
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "both relays signed", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.Why == "" && len(a.net.roster.WireGuardRelays()) == 2 && a.net.busy == ""
	})
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	l.homeConf = a.st.Network.PhoneAdd.Code.Text.Text()
	a.handle(NetworkPhoneNext{Step: 1})
	a.handle(NetworkPhoneNext{Step: 2})
	a.handle(NetworkPhoneDone{})
	l.id = a.net.roster.Phones[0].ID
	return l
}

// pixel is the phone in a's list.
func (l listTest) pixel(a *app) NetPhone {
	for _, p := range a.st.Network.Phones {
		if p.ID == l.id {
			return p
		}
	}
	return NetPhone{}
}

// up turns a tunnel on from conf.
func tunnelUp(t *testing.T, conf string) *wgphone.Phone {
	t.Helper()
	ph, err := wgphone.Up(atThisBox(conf))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	return ph
}

func atThisBox(conf string) string { return strings.ReplaceAll(conf, "203.0.113.7", "127.0.0.1") }

// works wants a handshake from conf's relay.
func works(t *testing.T, conf string) *wgphone.Phone {
	t.Helper()
	ph := tunnelUp(t, conf)
	if err := ph.AwaitHandshake(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	return ph
}

// dead wants none.
func dead(t *testing.T, conf string) {
	t.Helper()
	ph := tunnelUp(t, conf)
	defer ph.Close()
	if ph.AwaitHandshake(3*time.Second) == nil {
		t.Fatalf("a dead config's handshake with %v", ph.Config.Endpoint)
	}
}

// codes steps through the codes a shows of a phone in the network, and is
// their texts.
func codes(t *testing.T, a *app, title string, others ...*app) []string {
	t.Helper()
	waitAll(t, "the first code of "+title, func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.Title == title && add.Step == 1
	}, append(others, a)...)
	var out []string
	for !a.st.Network.PhoneAdd.Code.Start {
		out = append(out, a.st.Network.PhoneAdd.Code.Text.Text())
		a.handle(NetworkPhoneNext{Step: a.st.Network.PhoneAdd.Step})
	}
	return out
}

// Show the codes again unlocks the secrets, signs nothing, shows the code of
// the tunnel skipped at setup too, and both work. The row then says by
// which relay the phone came in, from where, and when; started again,
// kakel still knows.
func TestPhoneCodesAgain(t *testing.T) {
	l := startListTest(t)
	a := l.a
	if p := l.pixel(a); p.Name != "pixel" || !p.Here || !p.Handshake.IsZero() || p.Lost {
		t.Fatalf("pixel is %+v", p)
	}
	a.handle(NetworkPhoneCodes{ID: "nobody"})
	if a.net.adding != nil || !l.said.has("The phone is not in the network any more.") {
		t.Fatal("the codes of a phone that isn't there")
	}
	before := a.net.roster.Version
	a.secrets.Lock()
	a.handle(NetworkPhoneCodes{ID: l.id}) // The SSH key here unlocks them with no question.
	if a.secrets.Locked() {
		t.Fatal("the codes show with the secrets locked")
	}
	confs := codes(t, a, "pixel's codes")
	if len(confs) != 2 || confs[0] != l.homeConf {
		t.Fatalf("%d codes, the first the one before: %v", len(confs), confs[0] == l.homeConf)
	}
	a.handle(NetworkPhoneDone{})
	if a.net.adding != nil || a.net.roster.Version != before {
		t.Fatalf("version %d, from %d", a.net.roster.Version, before)
	}
	for i, through := range []string{"127.0.0.1", "127.0.0.1"} {
		ph := works(t, confs[i])
		shook, addr := time.Now(), []string{l.addr, l.picard}[i]
		waitFor(t, a, "the row to say the phone came in", func() bool { return a.net.phoneList.seen[l.id].Relay == addr })
		if took := time.Since(shook); took > 15*time.Second {
			t.Fatalf("the row took %v", took)
		}
		p := l.pixel(a)
		if !strings.HasPrefix(p.Through, through) || time.Since(p.Handshake) > 20*time.Second || !strings.HasPrefix(p.Endpoint, "127.0.0.1:") || !p.Status {
			t.Fatalf("the row holds %+v", p)
		}
		ph.Close()
		time.Sleep(1100 * time.Millisecond) // Handshakes are told in whole seconds.
	}
	if got := loadPhoneSeen(a.net.m)[l.id]; got != a.net.phoneList.seen[l.id] || got.Handshake == 0 {
		t.Fatalf("on disk: %+v", got)
	}
}

// Another kakel gives the phone a new key: the codes are there from then
// on, the old key stops on both relays, the new ones work, and the old key
// leaves the first kakel's secrets.
func TestGiveAPhoneANewKeyOnAnotherKakel(t *testing.T) {
	l := startListTest(t)
	a, b := l.a, netApp(t)
	l.joined(t, b, network.RoleAdmin, a)
	b.handle(ShowSettings{Tab: SettingsTabNetwork})
	waitAll(t, "pixel there", func() bool { return l.pixel(b).Known && l.pixel(b).KeptBy != "" && b.net.reached }, a, b)
	if l.pixel(b).Here || l.pixel(b).Lost {
		t.Fatalf("pixel there is %+v", l.pixel(b))
	}
	a.handle(NetworkPhoneCodes{ID: l.id})
	old := codes(t, a, "pixel's codes", b)
	was := phoneKeyRests
	phoneKeyRests = 0
	t.Cleanup(func() { phoneKeyRests = was })

	// The codes a shows are put away as b gives the phone its new key.
	b.handle(NetworkPhoneNewKey{ID: l.id})
	answerAll(t, "Give pixel a new key?", b, a)
	fresh := codes(t, b, "pixel's new codes", a)
	waitAll(t, "the first kakel to hear of it", func() bool { return a.net.adding == nil && !l.pixel(a).Here && l.pixel(a).KeptBy != "" }, a, b)
	if !l.said.has("pixel was given a new key on another kakel") {
		t.Fatal("the codes went with no word")
	}
	if len(fresh) != 2 || fresh[0] == old[0] {
		t.Fatalf("%d new codes", len(fresh))
	}
	if p := l.pixel(b); !p.Here || p.Lost {
		t.Fatalf("the second kakel has %+v", p)
	}
	for i := range fresh {
		dead(t, old[i])
		works(t, fresh[i]).Close()
	}
	waitAll(t, "the old key out of the first kakel's secrets", func() bool { return len(l.phoneItems(t)) == 0 }, a, b)
	if n := len(b.phoneItems(b.secrets, l.id)); n != 1 {
		t.Fatalf("the second kakel has %d keys of pixel", n)
	}
}

// answerAll is answer, while others run too.
func answerAll(t *testing.T, title string, a *app, others ...*app) Ask {
	t.Helper()
	waitAll(t, "the question "+title, func() bool { return len(a.st.Asks) > 0 }, append(others, a)...)
	q := a.st.Asks[0]
	if q.Title != title {
		t.Fatalf("asked %q, not %q", q.Title, title)
	}
	ans := AskAnswered{ID: q.ID, Yes: true, Answers: slices.Clone(q.Values)}
	for i := range q.Ticks {
		tick := ""
		if q.Ticked[i] {
			tick = "yes"
		}
		ans.Answers = append(ans.Answers, tick)
	}
	a.handle(ans)
	return q
}

// Removed, the phone's tunnels are dead within five seconds of the yes on
// both relays, one that was up too, and its key is out of the secrets.
func TestRemoveAPhone(t *testing.T) {
	l := startListTest(t)
	a := l.a
	a.handle(NetworkPhoneCodes{ID: l.id})
	confs := codes(t, a, "pixel's codes")
	a.handle(NetworkPhoneDone{})
	up := works(t, confs[0])
	page := func(within time.Duration) error {
		r, err := up.HTTP(within).Get("http://10.98.99.1")
		if err == nil {
			_ = r.Body.Close()
		}
		return err
	}
	if err := page(5 * time.Second); err != nil {
		t.Fatalf("the tunnel before: %v", err)
	}
	a.handle(NetworkPhoneRemove{ID: l.id})
	key := base64.StdEncoding.EncodeToString(a.net.roster.Phones[0].WireGuard)
	q := answerAll(t, "Remove pixel from Home?", a)
	if !q.Danger || len(q.Facts) != 1 || q.Facts[0].Name != "pixel · "+key[:5]+"…"+key[40:] || !strings.Contains(q.Text, "both relays at once") ||
		!strings.Contains(q.Text, "Its tunnels stay in the WireGuard app but reach nothing. Delete them there.") {
		t.Fatalf("the question is %+v", q)
	}
	yes := time.Now()
	waitFor(t, a, "pixel gone", func() bool { return len(a.st.Network.Phones) == 0 && a.net.busy == "" })
	// From here on neither relay takes the key, as what follows tries.
	if took := time.Since(yes); took > 5*time.Second {
		t.Fatalf("its tunnels took %v to die", took)
	}
	if page(2*time.Second) == nil {
		t.Fatal("the tunnel that was up works on")
	}
	if items := l.phoneItems(t); len(items) != 0 {
		t.Fatalf("the secrets hold %+v", items)
	}
	for _, conf := range confs {
		dead(t, conf)
	}
	if len(a.net.phoneList.seen) != 0 || len(loadPhoneSeen(a.net.m)) != 0 {
		t.Fatal("its last handshake is still kept")
	}
}

// A new name goes to the record and the secrets, signs nothing, and keeps
// who keeps the key. One taken is asked for again.
func TestRenameAPhone(t *testing.T) {
	l := startListTest(t)
	a := l.a
	before := a.net.roster.Version
	rename := func(to string) {
		t.Helper()
		waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
		a.handle(AskAnswered{ID: a.st.Asks[0].ID, Yes: true, Answers: []string{to}})
	}
	a.handle(NetworkPhoneRename{ID: l.id})
	rename("  ")
	waitFor(t, a, "the refusal", func() bool { return len(a.st.Asks) > 0 && a.st.Asks[0].Problem != "" })
	if !l.said.has("rename the phone pixel") {
		t.Fatal("the refusal is not in the Window Log")
	}
	rename("fairphone")
	waitFor(t, a, "the new name", func() bool { return l.pixel(a).Name == "fairphone" })
	if p := l.pixel(a); !p.Here || a.net.roster.Version != before {
		t.Fatalf("%+v, version %d from %d", p, a.net.roster.Version, before)
	}
	waitFor(t, a, "the key's new name", func() bool { return l.phoneItems(t)[0].Name == "Phone key: fairphone" })
}

// picard starts again with a new WireGuard key: its row says so, and the
// new key goes in with one version. Home's tunnel stays up, the notice
// names the phones to scan, and the new picard code works.
func TestARelaysWireGuardKeyChanged(t *testing.T) {
	l := startListTest(t)
	a := l.a
	home := works(t, l.homeConf)
	_ = l.srv2.Close()
	if err := os.Remove(filepath.Join(l.dir2, "wireguard_key")); err != nil {
		t.Fatal(err)
	}
	s, err := relay.NewNetworkServer(l.dir2)
	if err != nil {
		t.Fatal(err)
	}
	var ln net.Listener
	waitFor(t, a, "picard's address", func() bool { ln, err = net.Listen("tcp", l.picard); return err == nil })
	if _, err := s.StartWireGuard("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	waitFor(t, a, "picard's row to say so", func() bool { return a.st.Network.Relays[1].WireGuard == NetWGChanged })
	before := a.net.roster.Version
	a.handle(NetworkRelayKeyChanged{Relay: l.picard})
	name := a.phoneRelayName(l.picard)
	answerAll(t, "Use "+name+"'s new WireGuard key?", a)
	waitFor(t, a, "the new key in the network", func() bool { return a.st.Network.Relays[1].WireGuard == NetWGIn && a.net.busy == "" })
	if v := a.net.roster.Version; v != before+1 {
		t.Fatalf("version %d, from %d", v, before)
	}
	if !l.said.has("Each phone needs its " + name + " code again: pixel (codes on this kakel)") {
		t.Fatal("the notice doesn't say whose codes to scan")
	}
	a.handle(NetworkPhoneCodes{ID: l.id})
	confs := codes(t, a, "pixel's codes")
	if len(confs) != 2 || confs[0] != l.homeConf {
		t.Fatal("Home's code changed too")
	}
	works(t, confs[1])
	r, err := home.HTTP(5 * time.Second).Get("http://10.98.99.1")
	if err != nil {
		t.Fatalf("Home's tunnel: %v", err)
	}
	_ = r.Body.Close()
}

// The kakel that kept two phones' keys is removed: the question lists
// them, and Give them new keys here gives both new keys in the version
// that removes it, and shows each one's codes in turn. They work, and the
// old ones don't.
func TestRemoveAKakelThatKeptPhones(t *testing.T) {
	l := startListTest(t)
	a, b := l.a, netApp(t)
	// tablet is kept by a too.
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the first step", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Why == "" })
	a.handle(NetworkPhoneNext{Step: 0, Name: "tablet"})
	waitFor(t, a, "tablet's code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	a.handle(NetworkPhoneDone{})
	l.joined(t, b, network.RoleAdmin, a)
	waitAll(t, "the phones there", func() bool {
		ps := b.st.Network.Phones
		return len(ps) == 2 && ps[0].Known && ps[1].Known && b.net.reached
	}, a, b)
	gone := a.net.info.Device
	before := b.net.roster.Version
	b.handle(NetworkRemove{Device: gone})
	waitAll(t, "the question", func() bool { return len(b.st.Asks) > 0 }, a, b)
	q := b.st.Asks[0]
	if !strings.Contains(q.Text, "keeps the keys of pixel and tablet") || !slices.Equal(q.Ticks, []string{"Give them new keys here"}) || !slices.Equal(q.Ticked, []bool{true}) {
		t.Fatalf("the question is %q, %v", q.Text, q.Ticks)
	}
	answerAll(t, q.Title, b, a)
	pixel := codes(t, b, "pixel's new codes", a)
	if v := b.net.roster.Version; v != before+1 {
		t.Fatalf("version %d, from %d", v, before)
	}
	b.handle(NetworkPhoneDone{})
	tablet := codes(t, b, "tablet's new codes", a)
	b.handle(NetworkPhoneDone{})
	if b.net.adding != nil {
		t.Fatal("more codes than phones")
	}
	dead(t, l.homeConf)
	works(t, pixel[0]).Close()
	works(t, pixel[1]).Close()
	works(t, tablet[0]).Close()
	for _, p := range b.st.Network.Phones {
		if !p.Here || p.Lost {
			t.Fatalf("after, %+v", p)
		}
	}
}

// Without the tick, the phones' codes are lost, as their rows say.
func TestRemoveAKakelAndLeaveItsPhones(t *testing.T) {
	l := startListTest(t)
	a, b := l.a, netApp(t)
	l.joined(t, b, network.RoleAdmin, a)
	waitAll(t, "pixel there", func() bool { return l.pixel(b).Known && b.net.reached }, a, b)
	b.handle(NetworkRemove{Device: a.net.info.Device})
	waitAll(t, "the question", func() bool { return len(b.st.Asks) > 0 }, a, b)
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true, Answers: []string{""}})
	waitAll(t, "the codes lost", func() bool { return l.pixel(b).Lost }, a, b)
	if b.net.adding != nil {
		t.Fatal("codes show")
	}
	works(t, l.homeConf)
}

// Show the codes again for a phone whose adding was cut short takes its
// note out, so no clean-up takes off a phone that is in use.
func TestCodesAgainSettleAPhoneCutShort(t *testing.T) {
	l := startListTest(t)
	a := l.a
	p, _ := a.net.roster.Phone(l.id)
	if err := a.net.m.PhoneStarted(netmember.AddingPhone{ID: l.id, Name: "pixel", Key: phoneKeyText(p.WireGuard)}); err != nil {
		t.Fatal(err)
	}
	a.phoneNotes()
	a.showNetwork()
	if !l.pixel(a).CutShort {
		t.Fatal("not cut short")
	}
	a.handle(NetworkPhoneCodes{ID: l.id})
	codes(t, a, "pixel's codes")
	a.phoneSweep()
	waitFor(t, a, "the clean-up to end", func() bool { return !a.net.sweeping })
	if left, err := a.net.m.PhonesAdding(); err != nil || len(left) != 0 || l.pixel(a).CutShort || len(l.phoneItems(t)) != 1 {
		t.Fatalf("noted %+v, %v; pixel %+v", left, err, l.pixel(a))
	}
}

// What the relays say of a key the phone has no more counts for nothing,
// an older handshake replaces no newer one, and the Window Log has one line a
// minute at most for a phone that moves.
func TestPhoneStatusTaken(t *testing.T) {
	l := startListTest(t)
	a := l.a
	p, _ := a.net.roster.Phone(l.id)
	key, now := phoneKeyText(p.WireGuard), time.Now()
	st := func(key string, ago time.Duration, from string) []relay.PhoneStatus {
		return []relay.PhoneStatus{{ID: l.id, Key: key, Handshake: now.Add(-ago).Unix(), Endpoint: from}}
	}
	other := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	a.net.phoneList = phoneListHere{}
	if got := a.phoneStatus(l.addr, st(other, 0, "1.2.3.4:5"), now); len(got) != 0 || len(a.net.phoneList.seen) != 0 {
		t.Fatalf("an old key's handshake was taken: %+v", got)
	}
	a.showNetwork()
	if u := l.pixel(a).Unheard; len(u) != 1 {
		t.Fatalf("not heard from: %v", u)
	}
	a.phoneStatus(l.addr, st(key, time.Minute, "1.2.3.4:5"), now)
	a.phoneStatus(l.picard, st(key, time.Hour, "1.2.3.4:6"), now)
	if s := a.net.phoneList.seen[l.id]; s.Relay != l.addr || s.Endpoint != "1.2.3.4:5" {
		t.Fatalf("seen %+v", s)
	}
	count := func() int { return strings.Count(l.said.String(), "the phone pixel now reaches") }
	if count() != 0 {
		t.Fatal("the first address is said to be a change")
	}
	for i, c := range []struct {
		from  string
		after time.Duration
		lines int
	}{{"5.6.7.8:1", 0, 1}, {"5.6.7.8:2", 15 * time.Second, 1}, {"5.6.7.8:3", 30 * time.Second, 1}, {"5.6.7.8:3", 61 * time.Second, 2}, {"5.6.7.8:3", 200 * time.Second, 2}} {
		a.phoneStatus(l.addr, st(key, 0, c.from), now.Add(c.after))
		if count() != c.lines {
			t.Fatalf("step %d: %d lines, want %d", i, count(), c.lines)
		}
	}
	// Ahead of this clock, a handshake is now.
	later := now.Add(5 * time.Second)
	a.phoneStatus(l.picard, st(key, -time.Hour, "1.2.3.4:6"), later)
	if s := a.net.phoneList.seen[l.id]; s.Relay != l.picard || s.At != later.Unix() {
		t.Fatalf("seen %+v", s)
	}
}
