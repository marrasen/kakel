package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"maps"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
)

// phoneUseKakel has Add a phone start as it does outside the tests: all the
// computers, with a PIN.
func phoneUseKakel(t *testing.T) {
	t.Helper()
	was := phoneUseStart
	phoneUseStart = phoneUseNew
	t.Cleanup(func() { phoneUseStart = was })
}

// pairTest is the laptop's kakel adding the phone pixel, with kakel on it,
// through a real hub, with the phone's tunnel up.
type pairTest struct {
	phoneTest
	ph   *wgphone.Phone
	page string
	host ssh.PublicKey
}

// startPairTest adds pixel to open kakel on all the computers, through a hub
// that starts unticked, as it runs on no computer of the network: the last
// step says so, the hub is ticked there, and the code is shown again with its
// address for kakel, scanned, and the page goes on to the pairing.
func startPairTest(t *testing.T) *pairTest {
	t.Helper()
	phoneUseKakel(t)
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptop(t) })
	a := p.a
	dir := testhome.Dir(t)
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	a.out = &bytes.Buffer{}
	t.Cleanup(func() { _ = a.stopServing() })
	if err := a.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the step Computers", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Use != nil })
	if u := a.st.Network.PhoneAdd.Use; u.Use != NetUseAll || !u.PIN || len(u.Computers) != 2 || !u.Computers[0].Here || u.Computers[0].Old {
		t.Fatalf("the step starts with %+v", u)
	}
	a.handle(NetworkPhoneFor{Use: NetUseOnly, PIN: true})
	if a.st.Network.Problem == "" {
		t.Fatal("Only these with nothing ticked went on")
	}
	a.handle(NetworkPhoneFor{Use: NetUseAll, PIN: true})
	waitFor(t, a, "the step Name", func() bool { return a.st.Network.PhoneAdd.Use == nil })
	p.tried(t)
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Step == 1 })
	add := a.st.Network.PhoneAdd
	if labels := phoneStepLabels(add); labels[0] != "Computers" || labels[len(labels)-1] != "kakel on the phone" || !add.Kakel {
		t.Fatalf("the steps are %v", labels)
	}
	if strings.Contains(add.Code.Text.Text(), "10.98.100.") {
		t.Fatal("a hub nobody ticked is in the code")
	}
	for add.Step <= countCodes(add) {
		a.handle(NetworkPhoneNext{Step: add.Step})
		add = a.st.Network.PhoneAdd
	}
	pair := add.Pair
	if pair == nil || pair.Why == "" || len(pair.Hubs) != 1 || !pair.Hubs[0].Rented || pair.Text.Text() != "" {
		t.Fatalf("with no hub ticked, the last step is %+v", pair)
	}
	// Ticked there, the code scanned before lacks its address.
	a.handle(NetworkKakelHub{Relay: p.addr, On: true})
	waitFor(t, a, "the hub ticked", func() bool { pr := a.st.Network.PhoneAdd.Pair; return pr != nil && pr.Why == "" && pr.OldCode })
	a.handle(NetworkPhoneCodeAgain{})
	add = a.st.Network.PhoneAdd
	text := add.Code.Text.Text()
	if add.Step != 1 || !add.Code.Again || !strings.Contains(text, "10.98.100.1/32") {
		t.Fatalf("shown again, step %d, again %v:\n%s", add.Step, add.Code.Again, text)
	}
	ph, err := wgphone.Up(text)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := ph.AwaitHandshake(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the pairing", func() bool {
		add := a.st.Network.PhoneAdd
		if add.Step == 1 && add.Code.Reached {
			a.handle(NetworkPhoneNext{Step: 1})
		}
		return add.Pair != nil && add.Pair.Text.Text() != ""
	})
	host, err := a.net.cur.Load().HostSigner()
	if err != nil {
		t.Fatal(err)
	}
	return &pairTest{phoneTest: p, ph: ph, page: a.st.Network.PhoneAdd.Pair.Text.Text(), host: host.PublicKey()}
}

func phoneStepLabels(add *NetPhoneAdd) []string {
	var out []string
	for _, s := range add.Steps {
		out = append(out, s.Label)
	}
	return out
}

func countCodes(add *NetPhoneAdd) int {
	n := 0
	for _, s := range add.Steps {
		if s.Code {
			n++
		}
	}
	return n
}

// secret is the code's secret.
func (pt *pairTest) secret() string {
	_, s, _ := strings.Cut(pt.page, "#")
	return s
}

// browser is a new browser's key.
func newBrowser(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// dial signs the browser key in to the laptop's kakel through the hub, as the
// page does: a WebSocket at /to/<device> on the hub's address for kakel,
// carrying one serve connection. answer is what it gives when asked.
func (pt *pairTest) dial(t *testing.T, key ssh.Signer, answer func(ask serve.PhoneSays) string) (*serve.Window, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	at := "10.98.100.1"
	type dialed struct {
		w   *serve.Window
		err error
	}
	got := make(chan dialed, 1)
	go func() {
		w, err := serve.Dial(ctx, serve.DialConfig{
			Addr: "pixel's page",
			Reach: func(ctx context.Context) (net.Conn, error) {
				h := http.Header{}
				h.Set("Origin", "http://"+at)
				ws, _, err := websocket.Dial(ctx, "ws://"+at+"/to/"+pt.a.net.info.Device, &websocket.DialOptions{
					HTTPClient: &http.Client{Transport: &http.Transport{DialContext: pt.ph.DialContext}}, HTTPHeader: h})
				if err != nil {
					return nil, err
				}
				return websocket.NetConn(context.Background(), ws, websocket.MessageBinary), nil
			},
			Keys:    []ssh.Signer{key},
			HostKey: ssh.FixedHostKey(pt.host),
			Phone:   func(ask serve.PhoneSays) (string, error) { return answer(ask), nil },
		})
		got <- dialed{w, err}
	}()
	var d dialed
	waitFor(t, pt.a, "the page to sign in", func() bool {
		select {
		case d = <-got:
			return true
		default:
			return false
		}
	})
	if d.err == nil {
		t.Cleanup(func() { _ = d.w.Close() })
	}
	return d.w, d.err
}

// pairing answers as a page pairing does: the secret, the PIN and the
// browser's name.
func pairing(secret, pin, browser string) func(serve.PhoneSays) string {
	return func(serve.PhoneSays) string {
		return serve.PhonePairing{Secret: secret, PIN: pin, Browser: browser}.Encode()
	}
}

// keys are the browsers' keys the roster holds for pixel.
func (pt *pairTest) keys(t *testing.T) []network.PhoneBrowser {
	t.Helper()
	r, err := pt.a.net.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	k, _ := r.PhoneKakelOf(pt.a.st.Network.PhoneAdd.Pair.phoneID(pt.a))
	return k.Keys
}

// phoneID is the phone being added.
func (*NetPhonePair) phoneID(a *app) string { return a.net.adding.phone.ID }

// The pairing, with the real hub and serve.Dial through it: a wrong secret is
// refused, and limited; a PIN missing is asked for and not counted; the first
// browser pairs with its PIN, in one change of the roster, and is in at once;
// two at once both pair, with the first one's PIN; a fifth is refused; a late
// secret is refused; and after Done nothing pairs, and the secret is gone.
func TestPairAPhonesBrowser(t *testing.T) {
	pt := startPairTest(t)
	a := pt.a
	pair := a.net.adding.pair
	phone := a.net.adding.phone.ID

	// Wrong: refused as unpaired.
	if _, err := pt.dial(t, newBrowser(t), pairing("AAAAAAAAAAAAAAAAAAAAAA", "123456", "Firefox")); !pageRefused(err, serve.PhoneSays{Word: serve.PhoneUnpaired}) {
		t.Fatalf("a wrong secret: %v", err)
	}
	// A PIN missing: not in, and not counted.
	before := pair.wrongs
	if _, err := pt.dial(t, newBrowser(t), pairing(pt.secret(), "", "Firefox")); !pageRefused(err, serve.PhoneSays{Word: serve.PhonePairPIN}) {
		t.Fatalf("paired without the PIN, or refused as %v", err)
	}
	// A PIN not of six digits: the same.
	if _, err := pt.dial(t, newBrowser(t), pairing(pt.secret(), "12ab", "Firefox")); !pageRefused(err, serve.PhoneSays{Word: serve.PhonePairPIN}) {
		t.Fatalf("a PIN not of six digits: %v", err)
	}
	if pair.wrongs != before || len(pt.keys(t)) != 0 {
		t.Fatalf("a PIN missing was counted (%d, %d) or paired %v", before, pair.wrongs, pt.keys(t))
	}
	// The roster can't be changed: refused as failed, not counted, and
	// said on the step.
	sign := pair.sign
	pair.sign = func(context.Context, network.PhoneBrowser, string) error { return errors.New("the hub didn't answer") }
	before = pair.wrongs
	if _, err := pt.dial(t, newBrowser(t), pairing(pt.secret(), "123456", "Firefox")); refusedWord(err) != serve.PhoneFailed {
		t.Fatalf("a browser that couldn't be saved: %v", err)
	}
	pair.sign = sign
	waitFor(t, a, "the failure said", func() bool { return a.st.Network.PhoneAdd.Pair.Failed == "the hub didn't answer" })
	if pair.wrongs != before || len(pt.keys(t)) != 0 {
		t.Fatal("a browser that couldn't be saved was counted, or saved")
	}
	// Right: in, with the key and the PIN in one version.
	was, _ := pt.a.net.m.Roster()
	first := newBrowser(t)
	w, err := pt.dial(t, first, pairing(pt.secret(), "123456", "Chrome on Android"))
	if err != nil {
		t.Fatalf("the right secret and a PIN: %v", err)
	}
	// In without the PIN, as a browser that just gave it: in sight while
	// its connection is open, and its 15 minutes start as it goes.
	took := func() *pageTook {
		g := &a.net.page
		g.mu.Lock()
		defer g.mu.Unlock()
		t := g.took[pageBrowser{phone, string(first.PublicKey().Marshal())}]
		if t == nil {
			return nil
		}
		return &pageTook{conns: maps.Clone(t.conns), away: t.away}
	}
	waitFor(t, a, "the browser in sight", func() bool { t := took(); return t != nil && len(t.conns) == 1 && t.away == nil })
	_ = w.Close()
	waitFor(t, a, "the browser out of sight", func() bool { t := took(); return t != nil && len(t.conns) == 0 && t.away != nil })
	now, _ := pt.a.net.m.Roster()
	k, _ := now.PhoneKakelOf(phone)
	if now.Version != was.Version+1 || len(k.Keys) != 1 || k.PIN == nil || !k.PIN.Matches(phone, "123456") || k.Keys[0].Browser != "Chrome on Android" {
		t.Fatalf("version %d after %d: %+v", now.Version, was.Version, k)
	}
	waitFor(t, a, "the browser listed", func() bool {
		pr := a.st.Network.PhoneAdd.Pair
		return pr != nil && len(pr.Browsers) == 1 && pr.Browsers[0].Name == "Chrome on Android"
	})

	// Two at once: both in; the PIN stays the first one's.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		key := newBrowser(t)
		wg.Go(func() {
			_, errs[i] = pt.dial(t, key, func(ask serve.PhoneSays) string {
				pin := ""
				if ask.Word != serve.PhonePair {
					pin = "999999"
				}
				return pairing(pt.secret(), pin, "Safari")(ask)
			})
		})
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("two at once: %v", errs)
	}
	if k, _ := pt.a.net.m.PhoneKakel(phone); len(k.Keys) != 3 || !k.PIN.Matches(phone, "123456") {
		t.Fatalf("after two at once: %d keys, the PIN changed: %v", len(k.Keys), !k.PIN.Matches(phone, "123456"))
	}
	// Wrong ones are limited: the secret is made anew.
	old := pt.secret()
	for range pairWrongMost {
		if _, err := pt.dial(t, newBrowser(t), pairing("BBBBBBBBBBBBBBBBBBBBBB", "", "x")); err == nil {
			t.Fatal("a wrong secret paired")
		}
	}
	waitFor(t, a, "a new secret", func() bool { return a.st.Network.PhoneAdd.Pair.Text.Text() != pt.page })
	pt.page = a.st.Network.PhoneAdd.Pair.Text.Text()
	if pt.secret() == old {
		t.Fatal("the secret wasn't made anew")
	}

	// A fourth pairs; a fifth is refused.
	if _, err := pt.dial(t, newBrowser(t), pairing(pt.secret(), "", "Home screen")); err != nil {
		t.Fatalf("the fourth: %v", err)
	}
	if _, err := pt.dial(t, newBrowser(t), pairing(pt.secret(), "", "Fifth")); !pageRefused(err, serve.PhoneSays{Word: serve.PhoneUnpaired}) {
		t.Fatalf("a fifth browser: %v", err)
	}
	if n := len(pt.keys(t)); n != 4 {
		t.Fatalf("%d keys", n)
	}
	waitFor(t, a, "the step full", func() bool { return a.st.Network.PhoneAdd.Pair.Full })

	// Done: nothing pairs, and the secret is wiped.
	a.handle(NetworkPhoneDone{})
	if pair.code() != "" || pair.secret != [16]byte{} || a.net.pairs.now() != nil {
		t.Fatal("the secret outlived the step")
	}
	if pt.said.count(old) != 0 || pt.said.count(pt.secret()) != 0 || pt.said.count("123456") != 0 {
		t.Fatalf("a secret or the PIN is in the log:\n%s", pt.said)
	}
}

// A late secret, one made anew since, is refused; and so is any once the step
// closed in the middle, as a browser was on its way.
func TestALateSecretPairsNothing(t *testing.T) {
	pt := startPairTest(t)
	a := pt.a
	late := pt.secret()
	a.net.adding.pair.renewed()
	waitFor(t, a, "a new secret", func() bool { return a.st.Network.PhoneAdd.Pair.Text.Text() != pt.page })
	if _, err := pt.dial(t, newBrowser(t), pairing(late, "123456", "Firefox")); !pageRefused(err, serve.PhoneSays{Word: serve.PhoneUnpaired}) {
		t.Fatalf("a late secret: %v", err)
	}
	pt.page = a.st.Network.PhoneAdd.Pair.Text.Text()
	now := pt.secret()
	a.handle(NetworkPhoneDone{})
	if _, err := pt.dial(t, newBrowser(t), pairing(now, "123456", "Firefox")); !pageRefused(err, serve.PhoneSays{Word: serve.PhoneUnpaired}) {
		t.Fatalf("after the step closed: %v", err)
	}
	if k, _ := pt.a.net.m.PhoneKakel(a.st.Network.Phones[0].ID); len(k.Keys) != 0 {
		t.Fatalf("paired %v", k.Keys)
	}
	waitFor(t, a, "the row to say the phone isn't paired", func() bool {
		ps := a.st.Network.Phones
		return len(ps) == 1 && ps[0].Kakel && ps[0].Unpaired && ps[0].Uses == "all your computers"
	})
	if pt.said.count("no browser of it is paired with kakel yet") == 0 {
		t.Fatalf("what is left isn't said:\n%s", pt.said)
	}
}

// refusedWord is the word a refusal says, "" for none, and "other" for an
// error that is no refusal.
func refusedWord(err error) string {
	if err == nil {
		return ""
	}
	if r, ok := errors.AsType[*serve.PhoneRefusedError](err); ok {
		return r.Says.Word
	}
	return "other"
}

// pairAgain closes the step, and pairs pixel's browsers again by Show the
// codes again…, up to its last step's code.
func (pt *pairTest) pairAgain(t *testing.T) {
	t.Helper()
	a := pt.a
	phone := a.net.adding.phone.ID
	a.handle(NetworkPhoneDone{})
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.handle(NetworkPhoneCodes{ID: phone})
	waitFor(t, a, "the pairing again", func() bool {
		add := a.st.Network.PhoneAdd
		switch {
		case add == nil || a.net.busy != "":
			return false
		case add.Pair != nil && add.Pair.Text.Text() != "":
			return true
		case add.Pair == nil:
			a.handle(NetworkPhoneNext{Step: add.Step})
		}
		return false
	})
	pt.page = a.st.Network.PhoneAdd.Pair.Text.Text()
}

// Forgot the PIN?: a browser paired already scans the code again, and
// chooses a new PIN with the secret, whether it was asked for its PIN, waits,
// is locked, or was in without it. Without the secret it is answered as it
// would have been: six digits are tried as the PIN, and "" gets what it
// would have got. The new PIN ends a lock on every computer, and the phone's
// other browsers are asked for it.
func TestForgotThePIN(t *testing.T) {
	pt := startPairTest(t)
	a := pt.a
	phone := a.net.adding.phone.ID
	first, other := newBrowser(t), newBrowser(t)
	dial := func(key ssh.Signer, answer string) error {
		t.Helper()
		w, err := pt.dial(t, key, func(serve.PhoneSays) string { return answer })
		if w != nil {
			_ = w.Close()
		}
		return err
	}
	pairs := func(key ssh.Signer, pin string) error {
		t.Helper()
		w, err := pt.dial(t, key, pairing(pt.secret(), pin, "Firefox"))
		if w != nil {
			_ = w.Close()
		}
		return err
	}
	pinIs := func(pin string) {
		t.Helper()
		k, _ := a.net.m.PhoneKakel(phone)
		if k.PIN == nil || !k.PIN.Matches(phone, pin) {
			t.Fatalf("the PIN isn't %s", pin)
		}
	}
	// forget has this computer forget that the browsers gave the PIN, as
	// after 15 minutes out of sight.
	forget := func() {
		g := &a.net.page
		g.mu.Lock()
		g.took = nil
		g.mu.Unlock()
	}
	if err := pairs(first, "123456"); err != nil {
		t.Fatal(err)
	}
	if err := pairs(other, ""); err != nil {
		t.Fatal(err)
	}

	// In without its PIN: "" and six digits are let in as before; the
	// secret pairs again with a new PIN.
	pt.pairAgain(t)
	for _, answer := range []string{"", "999999"} {
		if err := dial(first, answer); err != nil {
			t.Fatalf("in without its PIN, answering %q: %v", answer, err)
		}
	}
	if err := pairs(first, "111111"); err != nil {
		t.Fatalf("in without its PIN, with the secret: %v", err)
	}
	pinIs("111111")
	// The other browser gave the old PIN: it is asked for the new one.
	if err := dial(other, ""); refusedWord(err) != serve.PhonePIN {
		t.Fatalf("the other browser after a new PIN: %v", err)
	}
	if err := dial(other, "111111"); err != nil {
		t.Fatalf("the other browser with the new PIN: %v", err)
	}

	// PIN forgotten: "" is asked for the PIN, the PIN lets it in, and the
	// secret pairs again.
	forget()
	pt.pairAgain(t)
	if err := dial(first, ""); refusedWord(err) != serve.PhonePIN {
		t.Fatalf("its PIN forgotten, answering nothing: %v", err)
	}
	if err := dial(first, "111111"); err != nil {
		t.Fatalf("its PIN forgotten, giving it: %v", err)
	}
	forget()
	if err := pairs(first, "222222"); err != nil {
		t.Fatalf("its PIN forgotten, with the secret: %v", err)
	}
	pinIs("222222")

	// Waiting after wrong PINs: six digits and "" are told to wait, and the
	// secret pairs again; the wait is gone with the new PIN.
	forget()
	pt.pairAgain(t)
	// The clock stands still, so the wait of three seconds lasts.
	at := time.Now()
	undo := netmember.SetNow(func() time.Time { return at })
	t.Cleanup(undo)
	for range netmember.PINTriesBeforeWait + 1 {
		if err := dial(first, "000000"); refusedWord(err) != serve.PhonePIN && refusedWord(err) != serve.PhoneWait {
			t.Fatalf("a wrong PIN: %v", err)
		}
	}
	for _, answer := range []string{"", "222222"} {
		if err := dial(first, answer); refusedWord(err) != serve.PhoneWait {
			t.Fatalf("waiting, answering %q: %v", answer, err)
		}
	}
	if err := pairs(first, "333333"); err != nil {
		t.Fatalf("waiting, with the secret: %v", err)
	}
	pinIs("333333")
	undo()
	if try, err := a.net.m.PhonePIN(phone); err != nil || try.Wait != 0 || try.Left != netmember.PINTriesBeforeLock {
		t.Fatalf("after the new PIN: %+v, %v", try, err)
	}

	// Locked, as every computer sees it: six digits and "" are told it is
	// locked, and the secret pairs again; no computer takes it for locked
	// after.
	forget()
	if err := a.net.m.LockPhone(phone); err != nil {
		t.Fatal(err)
	}
	if err := a.net.m.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := pt.m.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if locked, err := pt.m.PhoneLocked(phone); err != nil || !locked {
		t.Fatalf("the laptop doesn't see the lock: %v %v", locked, err)
	}
	pt.pairAgain(t)
	for _, answer := range []string{"", "333333"} {
		if err := dial(first, answer); refusedWord(err) != serve.PhoneLocked {
			t.Fatalf("locked, answering %q: %v", answer, err)
		}
	}
	if err := pairs(first, "444444"); err != nil {
		t.Fatalf("locked, with the secret: %v", err)
	}
	pinIs("444444")
	if err := pt.m.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*netmember.Member{a.net.m, pt.m} {
		if locked, err := m.PhoneLocked(phone); err != nil || locked {
			t.Fatalf("%s takes it for locked after the new PIN: %v %v", m.Info.DeviceName, locked, err)
		}
	}
	if err := dial(other, "444444"); err != nil {
		t.Fatalf("the other browser with the new PIN: %v", err)
	}
	if pt.said.count("444444") != 0 || pt.said.count("333333") != 0 {
		t.Fatal("a PIN is in the log")
	}
}
