//go:build !js

package phoneconn

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/serve"
)

// typed is the PINs a computer was given, without the "" the page answers
// with to hear what is asked.
func typed(c *computer) []string {
	var out []string
	for _, pin := range c.gate.tried() {
		if pin != "" {
			out = append(out, pin)
		}
	}
	return out
}

// A computer that asks for the PIN is answered with none first, which
// tries none: the page doesn't hold a sign-in open while the person types.
// The PIN typed is tried at one computer, and once it is right there, at the
// others. A wrong one is never given again by itself, and the PIN is never
// kept in the browser.
func TestThePINIsAskedForAndGivenOnce(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	nas := newComputer(t, h, "nas-id", "nas", key.PublicKey())
	for _, c := range []*computer{laptop, nas} {
		c.gate.set(func(g *gate) { g.pin = "2468" })
	}
	h.set(nil, "laptop-id", "nas-id")
	store := newMemStore()
	p := openPage(t, h, Config{Key: key, Store: store})
	v := p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN, "nas-id": AsksPIN})
	if c, _ := of(v, "laptop-id"); c.State.Tries != 5 || c.State.Wrong {
		t.Errorf("asked for the PIN, the laptop is %+v", c.State)
	}
	if got := laptop.gate.tried(); len(got) == 0 || len(typed(laptop)) != 0 {
		t.Errorf("before a PIN is typed, the laptop was given %q", got)
	}

	// Wrong: tried at one computer only, and not again by itself.
	p.Want("nas-id")
	p.PIN("1111")
	p.await(func(v View) string {
		if c, _ := of(v, "nas-id"); c.State.Kind != AsksPIN || !c.State.Wrong || c.State.Tries != 4 {
			return "waiting for the nas to say the PIN is wrong"
		}
		return ""
	})
	p.Retry("laptop-id")
	time.Sleep(time.Second)
	if got := typed(nas); !slices.Equal(got, []string{"1111"}) {
		t.Errorf("the nas was given %q", got)
	}
	if got := typed(laptop); len(got) != 0 {
		t.Errorf("the laptop was given %q, after the nas said it was wrong", got)
	}

	// Right: at the nas first, and then at the laptop.
	p.PIN("2468")
	p.awaitKinds(map[string]Kind{"laptop-id": Open, "nas-id": Open})
	if got := typed(nas); !slices.Equal(got, []string{"1111", "2468"}) {
		t.Errorf("the nas was given %q", got)
	}
	if got := typed(laptop); !slices.Equal(got, []string{"2468"}) {
		t.Errorf("the laptop was given %q", got)
	}
	store.mu.Lock()
	for k, v := range store.kept {
		if strings.Contains(v, "2468") || strings.Contains(v, "1111") {
			t.Errorf("the browser keeps a PIN in %q", k)
		}
	}
	store.mu.Unlock()
	if strings.Contains(p.logs.all(), "2468") {
		t.Errorf("the PIN is in the log:\n%s", p.logs.all())
	}
}

// A computer that waits a moment after a wrong PIN says so with the tries
// left, and as the wait ends asks for the PIN again by itself, with nothing
// connected to hear it. A PIN it refuses untried, as the wait is still on
// there, isn't lost: it is given as the wait ends.
func TestAWaitAfterAWrongPIN(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	laptop.gate.set(func(g *gate) { g.pin, g.wait = "2468", time.Second })
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key})
	p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN})
	p.PIN("1111")
	v := p.awaitKinds(map[string]Kind{"laptop-id": Wait})
	if c, _ := of(v, "laptop-id"); c.State.Tries != 4 || !c.State.Wrong || c.State.Seconds(time.Now()) != 1 {
		t.Errorf("waiting, the laptop is %+v", c.State)
	}
	_, before := h.counts()
	v = p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN})
	if c, _ := of(v, "laptop-id"); c.State.Tries != 4 || !c.State.Wrong {
		t.Errorf("after the wait, the laptop is %+v", c.State)
	}
	if _, after := h.counts(); after["laptop-id"] != before["laptop-id"] {
		t.Errorf("the laptop was connected to %d times as its wait ended", after["laptop-id"]-before["laptop-id"])
	}

	// The page's clock and the laptop's differ: it still waits.
	laptop.gate.set(func(g *gate) { g.until = time.Now().Add(time.Second) })
	p.PIN("2468")
	v = p.awaitKinds(map[string]Kind{"laptop-id": Wait})
	if c, _ := of(v, "laptop-id"); c.State.Wrong || c.State.Tries != 4 {
		t.Errorf("refused untried, the laptop is %+v", c.State)
	}
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	if got := typed(laptop); !slices.Equal(got, []string{"1111", "2468"}) {
		t.Errorf("the laptop was given %q", got)
	}
}

// A right PIN goes on to a computer that waits after a wrong one, as its
// wait ends: it isn't asked for again.
func TestARightPINReachesAComputerThatWaits(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	nas := newComputer(t, h, "nas-id", "nas", key.PublicKey())
	for _, c := range []*computer{laptop, nas} {
		c.gate.set(func(g *gate) { g.pin, g.wait = "2468", 2*time.Second })
	}
	h.set(nil, "laptop-id", "nas-id")
	p := openPage(t, h, Config{Key: key})
	p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN, "nas-id": AsksPIN})
	p.Want("laptop-id")
	p.PIN("1111")
	p.awaitKinds(map[string]Kind{"laptop-id": Wait, "nas-id": AsksPIN})
	p.PIN("2468")
	p.awaitKinds(map[string]Kind{"laptop-id": Open, "nas-id": Open})
	if got := typed(laptop); !slices.Equal(got, []string{"1111", "2468"}) {
		t.Errorf("the laptop was given %q", got)
	}
	if got := typed(nas); !slices.Equal(got, []string{"2468"}) {
		t.Errorf("the nas was given %q", got)
	}
}

// Too many wrong PINs lock the phone out: the computer says so, and is not
// tried again by itself.
func TestALockedPhone(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	laptop.gate.set(func(g *gate) { g.pin, g.left = "2468", 1 })
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key})
	p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN})
	p.PIN("1111")
	p.awaitKinds(map[string]Kind{"laptop-id": Locked})
	_, before := h.counts()
	time.Sleep(time.Second)
	if _, after := h.counts(); after["laptop-id"] != before["laptop-id"] {
		t.Errorf("locked, the laptop was tried %d times more", after["laptop-id"]-before["laptop-id"])
	}
	if got := typed(laptop); !slices.Equal(got, []string{"1111"}) {
		t.Errorf("the laptop was given %q", got)
	}
}

// Out of sight for Away, the page closes its connections, so a computer
// counts the PIN as no longer in use, and asks for it again after its 15
// minutes. Back in sight, they open again: by the key alone where the
// computer still remembers the PIN, and asking for it where it forgot.
func TestOutOfSightTheConnectionsAreClosed(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	laptop.gate.set(func(g *gate) { g.pin = "2468" })
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key, Away: 300 * time.Millisecond})
	p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN})
	p.PIN("2468")
	v := p.awaitKinds(map[string]Kind{"laptop-id": Open})
	first, _ := of(v, "laptop-id")

	// Out of sight, but not for long: still open.
	p.Sight(false)
	p.Sight(true)
	time.Sleep(500 * time.Millisecond)
	if laptop.conns() != 1 {
		t.Fatalf("out of sight for a moment, the laptop has %d of the phone's connections", laptop.conns())
	}

	p.Sight(false)
	deadline := time.Now().Add(longest)
	for laptop.conns() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("out of sight, the page still has its connection to the laptop")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(p.logs.all(), "connections closed until it is back") {
		t.Errorf("the log doesn't say the connections were closed:\n%s", p.logs.all())
	}
	if c, _ := of(p.View(), "laptop-id"); c.Window != nil {
		t.Error("closed out of sight, the laptop still has a window")
	}

	p.Sight(true)
	p.await(func(v View) string {
		if c, _ := of(v, "laptop-id"); c.State.Kind != Open || c.Window == first.Window {
			return "waiting for a new connection to the laptop"
		}
		return ""
	})

	// The laptop forgets the PIN, as 15 minutes passed with nothing open.
	p.Sight(false)
	for laptop.conns() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("out of sight again, the page still has its connection to the laptop")
		}
		time.Sleep(20 * time.Millisecond)
	}
	laptop.gate.set(func(g *gate) { clear(g.took) })
	p.Sight(true)
	p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN})
	if got := typed(laptop); !slices.Equal(got, []string{"2468"}) {
		t.Errorf("the page gave the laptop %q: the PIN was given again by itself", got)
	}
}

// A computer that sends the phone away, as its gate asks something new of
// it, is tried once more to hear why: as the PIN is asked for again after
// 15 minutes out of sight. On the way, the page shows it connecting, never
// a refusal.
func TestSentAwayItIsAskedWhy(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key})
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	laptop.gate.set(func(g *gate) { g.pin = "2468" })
	laptop.mu.Lock()
	srv := laptop.srv
	laptop.mu.Unlock()
	// Every state the page is told of, from here.
	seen := make(chan Kind, 64)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			if c, ok := of(p.View(), "laptop-id"); ok {
				select {
				case seen <- c.State.Kind:
				default:
				}
			}
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	if ended := srv.RecheckPhones(); len(ended) != 1 {
		t.Fatalf("the recheck sent %d away", len(ended))
	}
	p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN})
	for {
		select {
		case k := <-seen:
			if k != Open && k != Connecting && k != AsksPIN {
				t.Errorf("on the way to asking for the PIN, the page showed %v", k)
			}
			continue
		default:
		}
		break
	}
	if strings.Contains(p.logs.all(), NotAllowed.String()) {
		t.Errorf("the log says %q:\n%s", NotAllowed, p.logs.all())
	}

	// Sent away out of sight, it waits connecting, and asks as the page
	// is back.
	laptop.gate.set(func(g *gate) { clear(g.took); g.pin = "" })
	p.Retry("laptop-id")
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	p.Sight(false)
	laptop.gate.set(func(g *gate) { g.pin = "2468" })
	srv.RecheckPhones()
	p.await(func(v View) string {
		if c, _ := of(v, "laptop-id"); c.State.Kind != Connecting {
			return "waiting for the laptop to be connecting, out of sight"
		}
		return ""
	})
	p.Sight(true)
	p.awaitKinds(map[string]Kind{"laptop-id": AsksPIN})
}

// What each word of a refusal is.
func TestTheRefusalsWords(t *testing.T) {
	for says, want := range map[serve.PhoneSays]refusal{
		{Word: serve.PhonePIN, N: 7}:           {kind: AsksPIN, tries: 7},
		{Word: serve.PhonePIN, N: 5, Wait: 3}:  {kind: Wait, tries: 5, wait: 3, counted: true},
		{Word: serve.PhoneWait, N: 4, Wait: 2}: {kind: Wait, tries: 4, wait: 2},
		{Word: serve.PhoneLocked}:              {kind: Locked},
		{Word: serve.PhoneUnpaired}:            {kind: Unpaired},
		{Word: serve.PhonePair}:                {kind: Unpaired},
		{Word: serve.PhonePairPIN}:             {kind: ChoosePIN},
	} {
		got, ok := refusedBy(&serve.PhoneRefusedError{Says: says})
		if !ok || got != want {
			t.Errorf("%v: %+v", says, got)
		}
	}
	if _, ok := refusedBy(&serve.GoneError{Why: "kicked"}); !ok {
		t.Error("a GoneError says nothing")
	}
}

// Pairing where a PIN is to be chosen: the secret goes alone first, which
// counts nothing and says the code is good; the PIN chosen goes with it
// next, and the browser is in. Another computer that says unpaired is tried
// again as it hears of it, and given the PIN chosen where it asks for one.
// Neither the secret nor the PIN is logged or kept.
func TestABrowserPairsAndChoosesItsPIN(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	other := browserKey(t)
	// Both computers know another browser, not this one.
	laptop := newComputer(t, h, "laptop-id", "laptop", other.PublicKey())
	nas := newComputer(t, h, "nas-id", "nas", other.PublicKey())
	secret := "c2VjcmV0c2VjcmV0c2VjcmV0"
	laptop.pairer.set(secret, true)
	h.set(nil, "laptop-id", "nas-id")
	store := newMemStore()
	p := openPage(t, h, Config{Key: key, Store: store, Browser: "Firefox"})
	p.awaitKinds(map[string]Kind{"laptop-id": Unpaired, "nas-id": Unpaired})
	p.Pair(secret)
	p.awaitKinds(map[string]Kind{"laptop-id": ChoosePIN, "nas-id": Unpaired})
	if got := laptop.pairer.answers(); len(got) != 1 || got[0].Secret != secret || got[0].PIN != "" || got[0].Browser != "Firefox" {
		t.Fatalf("the laptop was answered %+v", got)
	}
	// The nas hears of the browser by the roster, a moment later, and asks
	// for the PIN chosen.
	go func() {
		time.Sleep(300 * time.Millisecond)
		nas.gate.set(func(g *gate) {
			g.keys[string(key.PublicKey().Marshal())] = true
			g.pin = "135790"
		})
	}()
	p.ChoosePIN("135790")
	v := p.awaitKinds(map[string]Kind{"laptop-id": Open, "nas-id": Open})
	if !v.Paired {
		t.Error("the page doesn't say it paired")
	}
	if v.Phone != "pixel" {
		t.Errorf("the phone is called %q", v.Phone)
	}
	if got := typed(nas); !slices.Equal(got, []string{"135790"}) {
		t.Errorf("the nas was given %q", got)
	}
	store.mu.Lock()
	for k, v := range store.kept {
		if strings.Contains(v, secret) || strings.Contains(v, "135790") {
			t.Errorf("the browser keeps a secret in %q", k)
		}
	}
	store.mu.Unlock()
	if l := p.logs.all(); strings.Contains(l, secret) || strings.Contains(l, "135790") {
		t.Errorf("a secret was logged:\n%s", l)
	}
}

// A computer that asked for the PIN before the browser paired at another,
// as when the codes are shown again for a PIN forgotten, is given the PIN
// chosen: the person isn't asked for it again a moment later.
func TestAComputerThatAskedIsGivenThePINChosen(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", browserKey(t).PublicKey())
	nas := newComputer(t, h, "nas-id", "nas", key.PublicKey())
	nas.gate.set(func(g *gate) { g.pin = "135790" })
	secret := "c2VjcmV0c2VjcmV0c2VjcmV0"
	laptop.pairer.set(secret, true)
	h.set(nil, "laptop-id", "nas-id")
	p := openPage(t, h, Config{Key: key, Store: newMemStore(), Browser: "Firefox"})
	p.awaitKinds(map[string]Kind{"laptop-id": Unpaired, "nas-id": AsksPIN})
	p.Pair(secret)
	p.awaitKinds(map[string]Kind{"laptop-id": ChoosePIN, "nas-id": AsksPIN})
	p.ChoosePIN("135790")
	p.awaitKinds(map[string]Kind{"laptop-id": Open, "nas-id": Open})
	if got := typed(nas); !slices.Equal(got, []string{"135790"}) {
		t.Errorf("the nas was given %q", got)
	}
}

// A code used up, or whose step closed, is refused as unpaired: the page
// says so, and gives that computer the secret no more.
func TestAUsedCodeIsUnpaired(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", browserKey(t).PublicKey())
	laptop.pairer.set("the new one", false)
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key})
	p.Pair("an old one")
	p.await(func(v View) string {
		if c, _ := of(v, "laptop-id"); c.State.Kind != Unpaired || !c.State.Wrong {
			return "waiting for the laptop to refuse the secret"
		}
		return ""
	})
	p.Retry("laptop-id")
	time.Sleep(500 * time.Millisecond)
	if got := laptop.pairer.answers(); len(got) != 1 {
		t.Errorf("the secret was given %d times", len(got))
	}
	if c, _ := of(p.View(), "laptop-id"); c.State.Kind != Unpaired || !c.State.Wrong {
		t.Errorf("tried again, the laptop is %+v", c.State)
	}
}

// A browser paired before is let in without the secret: the page may take
// it off its address.
func TestABrowserPairedBeforeIsInWithout(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key})
	p.Pair("c2VjcmV0c2VjcmV0c2VjcmV0")
	v := p.awaitKinds(map[string]Kind{"laptop-id": Open})
	if v.Paired || !v.InWithout {
		t.Errorf("paired %v, in without the secret %v", v.Paired, v.InWithout)
	}
}

// A computer refuses a phone's ping, as it isn't on what a phone may ask:
// refused, it still answered, and the connection is taken for alive.
func TestARefusedPingIsAnAnswer(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key})
	v := p.awaitKinds(map[string]Kind{"laptop-id": Open})
	c, _ := of(v, "laptop-id")
	if err := c.Window.Ping(time.Second); err != nil {
		t.Fatalf("the ping: %v", err)
	}
	// Into sight again, each connection is pinged: still the same one.
	p.Sight(false)
	p.Sight(true)
	time.Sleep(500 * time.Millisecond)
	if now, _ := of(p.View(), "laptop-id"); now.Window != c.Window || now.State.Kind != Open {
		t.Errorf("pinged, the laptop is %v, on a new connection: %v", now.State.Kind, now.Window != c.Window)
	}
}

// A browser paired already is asked for the secret and a PIN chosen while
// a pairing step is open: with no secret, the page answers as if asked for
// the PIN, the PIN it holds or "". Asked for the secret alone, it has
// nothing to answer.
func TestAPairedBrowserWithNoSecretAnswersAsForThePIN(t *testing.T) {
	for _, held := range []string{"135790", ""} {
		var cfg serve.DialConfig
		var asks []asked
		signIn(&cfg, func(a asked) string {
			asks = append(asks, a)
			if a.pair {
				return ""
			}
			return held
		})
		got, err := cfg.Phone(serve.PhoneSays{Word: serve.PhonePairPIN})
		if err != nil || got != held {
			t.Errorf("holding %q, it answered %q, %v", held, got, err)
		}
		if want := []asked{{pair: true, choose: true}, {}}; !slices.Equal(asks, want) {
			t.Errorf("it asked %+v, not %+v", asks, want)
		}
	}
	var cfg serve.DialConfig
	signIn(&cfg, func(asked) string { return "" })
	if _, err := cfg.Phone(serve.PhoneSays{Word: serve.PhonePair}); !errors.Is(err, errNoSecret) {
		t.Errorf("asked for the secret alone, with none: %v", err)
	}
}

// A right secret the computer couldn't save the pairing of is Failed, not
// Unpaired: nothing was counted, and the page lets the person try again.
func TestAPairingNotSavedIsFailed(t *testing.T) {
	r, ok := refusedBy(&serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneFailed}})
	if !ok || r.kind != Failed {
		t.Errorf("failed is read as %+v, %v", r, ok)
	}
}
