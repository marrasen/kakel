package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Giving a phone a new key, and taking it off, when something goes wrong
// on the way: a relay away, the answer lost, the disk full.

// lostPhone is a kakel behind a relay that can be cut, with the phone
// pixel in the network and its codes put away.
type lostPhone struct {
	cutPhone
	// id is pixel's ID.
	id string
}

func startLostPhone(t *testing.T) lostPhone {
	t.Helper()
	l := lostPhone{cutPhone: startCutPhone(t)}
	a := l.a
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "pixel's code", func() bool { return a.st.Network.PhoneAdd.Step == 1 })
	a.handle(NetworkPhoneDone{})
	l.id = a.net.roster.Phones[0].ID
	return l
}

// lose runs do with Home cut off as it takes a new version, before it says
// so: its answer is lost.
func (c cutPhone) lose(do func() error) error {
	was := c.rosterOn(c.proxy.to, c.homePin).Version
	var once sync.Once
	c.proxy.setBefore(func() {
		if r := c.rosterOn(c.proxy.to, c.homePin); r != nil && r.Version > was {
			once.Do(func() { c.proxy.setCut(true) })
		}
	})
	defer c.proxy.setBefore(nil)
	return do()
}

// losesAnswers has the answer to the next new key, and to the next
// removal of a phone, get lost. With back, Home answers again right after.
func (c cutPhone) losesAnswers(t *testing.T, back bool) {
	give, take := phoneGiveKey, phoneTakeAway
	t.Cleanup(func() { phoneGiveKey, phoneTakeAway = give, take })
	lost := func(do func() error) error {
		err := c.lose(do)
		if err == nil {
			t.Error("the answer wasn't lost")
		}
		if back {
			c.proxy.setCut(false)
		}
		return err
	}
	var once, twice sync.Once
	phoneGiveKey = func(m *netmember.Member, ctx context.Context, admin ed25519.PrivateKey, id string, key []byte) (err error) {
		do := func() error { return give(m, ctx, admin, id, key) }
		ran := false
		once.Do(func() { err, ran = lost(do), true })
		if !ran {
			err = do()
		}
		return err
	}
	phoneTakeAway = func(m *netmember.Member, ctx context.Context, admin ed25519.PrivateKey, id string) (err error) {
		do := func() error { return take(m, ctx, admin, id) }
		ran := false
		twice.Do(func() { err, ran = lost(do), true })
		if !ran {
			err = do()
		}
		return err
	}
}

// picardBack starts picard again after picardSrv was closed.
func (c cutPhone) picardBack(t *testing.T) {
	t.Helper()
	s, err := relay.NewNetworkServer(c.picardDir)
	if err != nil {
		t.Fatal(err)
	}
	var ln net.Listener
	waitFor(t, c.a, "picard's address", func() bool { ln, err = net.Listen("tcp", c.picard); return err == nil })
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
}

// lastNotice is the body of a's last notice that failed or worked under
// title, and false for none.
func lastNotice(a *app, title string) (string, bool) {
	for _, n := range slices.Backward(a.st.Notices) {
		if n.Title == title {
			return n.Body, true
		}
	}
	return "", false
}

// says waits for the notice title, and wants each of words in it and in
// the Window Log.
func (p phoneTest) says(t *testing.T, a *app, title string, words ...string) string {
	t.Helper()
	body := ""
	waitFor(t, a, "the notice "+title, func() bool {
		b, ok := lastNotice(a, title)
		body = b
		return ok
	})
	for _, w := range words {
		if !strings.Contains(body, w) {
			t.Fatalf("%s: %q doesn't say %q", title, body, w)
		}
	}
	if !p.said.has(title) {
		t.Fatalf("%q is not in the Window Log", title)
	}
	return body
}

// restsNot has the clean-up take keys made this minute too.
func restsNot(t *testing.T) {
	was := phoneKeyRests
	phoneKeyRests = 0
	t.Cleanup(func() { phoneKeyRests = was })
}

// With picard away, a new key goes to Home: its codes show, the old key
// is kept, and the notice says where it still works. That is so whether
// Home's answer came or was lost. The old key goes once picard is back.
func TestANewPhoneKeyWithARelayAway(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "answered", true: "the answer lost"}[lost], func(t *testing.T) {
			l := startLostPhone(t)
			a := l.a
			restsNot(t)
			_ = l.picardSrv.Close()
			if lost {
				l.losesAnswers(t, true)
			}
			a.handle(NetworkPhoneNewKey{ID: l.id})
			answerAll(t, "Give pixel a new key?", a)
			waitFor(t, a, "the new codes", func() bool {
				add := a.st.Network.PhoneAdd
				return add != nil && add.Title == "pixel's new codes"
			})
			l.says(t, a, "pixel's old key still works on a relay", "the old key works there")
			if _, ok := lastNotice(a, "Gave pixel a new key, with trouble"); ok {
				t.Fatal("trouble, with the key in the network and its codes shown")
			}
			if n := len(l.phoneItems(t)); n != 2 {
				t.Fatalf("the secrets hold %d keys, not the old and the new", n)
			}
			a.handle(NetworkPhoneDone{})
			l.picardBack(t)
			a.netWake()
			waitFor(t, a, "the old key out of the secrets", func() bool { return len(l.phoneItems(t)) == 1 })
			if got := phoneItemKey(a.secrets, l.phoneItems(t)[0].ID); !bytes.Equal(got, a.net.roster.Phones[0].WireGuard) {
				t.Fatal("the key left is not the phone's")
			}
		})
	}
}

// With every relay away nothing is signed, and the notice says so.
func TestANewPhoneKeyWithEveryRelayAway(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	_ = l.picardSrv.Close()
	l.proxy.setCut(true)
	old := l.phoneItems(t)[0].ID
	a.handle(NetworkPhoneNewKey{ID: l.id})
	answerAll(t, "Give pixel a new key?", a)
	l.says(t, a, "Couldn't give pixel a new key", "Nothing was changed", "old key still works")
	if items := l.phoneItems(t); len(items) != 1 || items[0].ID != old {
		t.Fatalf("the secrets hold %+v", items)
	}
	a.handle(NetworkPhoneRemove{ID: l.id})
	answerAll(t, "Remove pixel from Home?", a)
	l.says(t, a, "Couldn't remove pixel", "Nothing was changed")
	if items := l.phoneItems(t); len(items) != 1 {
		t.Fatalf("the secrets hold %+v", items)
	}
}

// Home's answer is lost and it stays away: nobody knows, so the new key
// stays too. Once Home is back this kakel keeps the phone's key, the
// phone's new one, and the old one goes.
func TestANewPhoneKeyNotKnownYet(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	l.losesAnswers(t, false)
	a.handle(NetworkPhoneNewKey{ID: l.id})
	answerAll(t, "Give pixel a new key?", a)
	l.says(t, a, "Not known yet whether pixel has a new key", "kakel keeps the new key in your secrets")
	if n := len(l.phoneItems(t)); n != 2 {
		t.Fatalf("the secrets hold %d keys", n)
	}
	restsNot(t)
	l.proxy.setCut(false)
	a.netWake()
	waitFor(t, a, "the old key out of the secrets", func() bool { return len(l.phoneItems(t)) == 1 })
	if got := phoneItemKey(a.secrets, l.phoneItems(t)[0].ID); !bytes.Equal(got, a.net.roster.Phones[0].WireGuard) {
		t.Fatal("the key left is not the phone's")
	}
}

// A removal whose answer is lost is asked about, and said to be done.
func TestRemoveAPhoneAnswerLost(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	l.losesAnswers(t, true)
	a.handle(NetworkPhoneRemove{ID: l.id})
	answerAll(t, "Remove pixel from Home?", a)
	waitFor(t, a, "an answer", func() bool { return a.net.busy == "" && len(a.st.Notices) > 0 })
	if why, ok := lastNotice(a, "Couldn't remove pixel"); ok {
		t.Fatalf("it was removed, and the notice says it wasn't: %s", why)
	}
	l.says(t, a, "Removed pixel")
	if len(a.net.roster.Phones) != 0 || len(l.phoneItems(t)) != 0 || len(a.net.phoneNames) != 0 {
		t.Fatalf("left: %d phones, %d keys, records %v", len(a.net.roster.Phones), len(l.phoneItems(t)), a.net.phoneNames)
	}
}

// A removal nobody can be asked about isn't said to have failed. Once
// Home is back the phone is gone, and its key and record go too.
func TestRemoveAPhoneNotKnownYet(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	l.losesAnswers(t, false)
	a.handle(NetworkPhoneRemove{ID: l.id})
	answerAll(t, "Remove pixel from Home?", a)
	l.says(t, a, "Not known yet whether pixel was removed", "remove it again")
	if n := len(l.phoneItems(t)); n != 1 {
		t.Fatalf("the secrets hold %d keys", n)
	}
	l.proxy.setCut(false)
	a.netWake()
	waitFor(t, a, "pixel, its key and its record gone", func() bool {
		return len(a.st.Network.Phones) == 0 && len(l.phoneItems(t)) == 0 && len(a.net.phoneNames) == 0
	})
}

// Removed with picard away, the phone still connects there, and no
// kakel that knows lets it in, as the notice says. Its key goes once
// picard is back.
func TestRemoveAPhoneWithARelayAway(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	_ = l.picardSrv.Close()
	a.handle(NetworkPhoneRemove{ID: l.id})
	answerAll(t, "Remove pixel from Home?", a)
	says := l.says(t, a, "pixel's key still works on a relay", "refuse")
	if strings.Contains(says, "gets in there") {
		t.Fatalf("it says %q", says)
	}
	if n := len(l.phoneItems(t)); n != 1 {
		t.Fatalf("the secrets hold %d keys", n)
	}
	l.picardBack(t)
	a.netWake()
	waitFor(t, a, "its key out of the secrets", func() bool { return len(l.phoneItems(t)) == 0 })
}

// removesKeeper has b join l's network, and ask to remove a, which keeps
// pixel's key: the question waits, its tick on.
func (l lostPhone) removesKeeper(t *testing.T) (b *app, title string) {
	t.Helper()
	a := l.a
	b = netApp(t)
	l.joined(t, b, network.RoleAdmin, a)
	b.handle(ShowSettings{Tab: SettingsTabNetwork})
	waitAll(t, "pixel there", func() bool {
		ps, rls := b.st.Network.Phones, b.st.Network.Relays
		return len(ps) == 1 && ps[0].Known && ps[0].KeptBy != "" && len(rls) == 2 && rls[0].Reached && rls[1].Reached
	}, a, b)
	b.handle(NetworkRemove{Device: a.net.info.Device})
	waitAll(t, "the question", func() bool { return len(b.st.Asks) > 0 }, a, b)
	return b, b.st.Asks[0].Title
}

// keyOf is the public half of the only phone key b holds, nil for another
// number of them.
func keyOf(b *app, id string) []byte {
	if items := b.phoneItems(b.secrets, id); len(items) == 1 {
		return phoneItemKey(b.secrets, items[0].ID)
	}
	return nil
}

// The relay takes the version that removes the kakel and gives pixel its
// new key, and this kakel can't write it down. The new key is in use, so
// it stays, and the user is told. Once the disk takes it again, the
// codes show.
func TestPhonesNewKeysStayWhenTheRosterCantBeKept(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no read-only folders to play a full disk with")
	}
	l := startLostPhone(t)
	a := l.a
	b, title := l.removesKeeper(t)
	dir := filepath.Join(b.net.m.Dir, "store", "roster")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	answerAll(t, title, b, a)
	waitAll(t, "the removal", func() bool { return b.net.busy == "" && l.said.has("with trouble") }, a, b)
	key := keyOf(b, l.id)
	if on := l.rosterOn(l.proxy.to, l.homePin).Phones[0]; key == nil || !bytes.Equal(on.WireGuard, key) {
		t.Fatal("pixel's new key, which the relay holds, is out of the secrets")
	}
	waitAll(t, "the word of it", func() bool { _, ok := lastNotice(b, "Not known yet whether pixel has a new key"); return ok }, a, b)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b.netWake()
	waitAll(t, "pixel kept here", func() bool { ps := b.st.Network.Phones; return len(ps) == 1 && ps[0].Here && !ps[0].Lost }, a, b)
	b.handle(NetworkPhoneCodes{ID: l.id})
	waitAll(t, "pixel's codes", func() bool { add := b.st.Network.PhoneAdd; return add != nil && add.Step == 1 }, a, b)
}

// The relay's answer to the removal is lost: the new key stays, and the
// notice says the phone may have it already. Once the relay is back this
// kakel keeps pixel's key.
func TestPhonesNewKeysWhenTheRemovalIsUnsure(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	b, title := l.removesKeeper(t)
	was := l.rosterOn(l.proxy.to, l.homePin).Version
	var once sync.Once
	l.proxy.setBefore(func() {
		if r := l.rosterOn(l.proxy.to, l.homePin); r != nil && r.Version > was {
			once.Do(func() { l.proxy.setCut(true) })
		}
	})
	answerAll(t, title, b, a)
	says := ""
	waitAll(t, "the notice", func() bool {
		for _, n := range b.st.Notices {
			if strings.HasPrefix(n.Title, "Not known yet whether") && strings.HasSuffix(n.Title, "was removed") {
				says = n.Body
			}
		}
		return says != ""
	}, a, b)
	l.proxy.setBefore(nil)
	if !strings.Contains(says, "pixel may have its new key already") {
		t.Fatalf("it says %q", says)
	}
	key := keyOf(b, l.id)
	if key == nil {
		t.Fatal("the new key is gone")
	}
	l.proxy.setCut(false)
	b.netWake()
	waitAll(t, "pixel kept here", func() bool { ps := b.st.Network.Phones; return len(ps) == 1 && ps[0].Here && !ps[0].Lost }, a, b)
	if !bytes.Equal(b.net.roster.Phones[0].WireGuard, key) || !bytes.Equal(keyOf(b, l.id), key) {
		t.Fatal("pixel's key is not the one kept")
	}
}

// A removal that can't start, every relay away, changes nothing. The new
// keys go once every relay says no phone has them.
func TestPhonesNewKeysWhenTheRemovalFails(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	b, title := l.removesKeeper(t)
	old := b.net.roster.Phones[0].WireGuard
	_ = l.picardSrv.Close()
	l.proxy.setCut(true)
	answerAll(t, title, b, a)
	waitAll(t, "the question to say it", func() bool {
		return b.net.busy == "" && strings.Contains(removing(b).Problem, "No hub or relay of the network answers now")
	}, a, b)
	if !l.said.has(title + ": ") {
		t.Error("what went wrong isn't in the Window Log")
	}
	if keyOf(b, l.id) == nil || !l.said.has("made for pixel stays in your secrets") {
		t.Fatal("the new key went before any relay was asked, or the Window Log doesn't say it stays")
	}
	restsNot(t)
	l.picardBack(t)
	l.proxy.setCut(false)
	b.netWake()
	waitAll(t, "the new key out of the secrets", func() bool { return len(b.phoneItems(b.secrets, l.id)) == 0 }, a, b)
	if !bytes.Equal(b.net.roster.Phones[0].WireGuard, old) {
		t.Fatal("pixel has another key")
	}
}

// phoneTidy says this kakel keeps a key its secrets hold when nobody in
// the network is said to: no record, none named, or one no longer in the
// roster, as this kakel was before its keys were replaced. It takes it
// from no kakel that is still there.
func TestPhoneTidyTakesAPhoneNobodyKeeps(t *testing.T) {
	l := startLostPhone(t)
	a, m := l.a, l.a.net.m
	self, live, gone := a.net.info.Device, l.m.Info.Device, network.NewID()
	p, _ := a.net.roster.Phone(l.id)
	now, old := base64.StdEncoding.EncodeToString(p.WireGuard), base64.StdEncoding.EncodeToString(make([]byte, 32))
	for _, c := range []struct {
		what, keptBy, made string
		record, takes      bool
		key                string
	}{
		{"its keeper left, as this kakel's old ID", gone, gone, true, true, now},
		{"its keeper left", gone, self, true, true, now},
		{"no keeper named", "", gone, true, true, ""},
		{"no record", "", self, false, true, ""},
		{"no record, and made with the old ID", "", gone, false, true, ""},
		{"made here, and another kakel keeps the key before", live, self, true, true, old},
		{"made here, and another kakel keeps one not named", live, self, true, true, ""},
		{"made here, and another kakel keeps a copy", live, self, true, false, now},
		{"kept by another kakel that is here", live, live, true, false, now},
		{"kept by another kakel, made by one that left", live, gone, true, false, now},
		{"no record, and made by another kakel that is here", "", live, false, false, ""},
	} {
		t.Run(c.what, func(t *testing.T) {
			it := l.phoneItems(t)[0]
			it.Device = c.made
			if _, err := a.secrets.PutDetails(it); err != nil {
				t.Fatal(err)
			}
			a.net.mu.Lock()
			var err error
			if c.record {
				b, _ := json.Marshal(netmember.PhoneBody{Phone: l.id, Name: "pixel", KeptBy: c.keptBy, Key: c.key})
				err = m.WriteShared(l.id, network.KindPhone, b)
			} else {
				err = m.DeleteShared(l.id, network.KindPhone)
			}
			a.net.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			a.phoneRosterNow(m)
			a.phoneTidy(m, a.secrets)
			if !c.takes {
				waitFor(t, a, "a moment", func() bool { time.Sleep(50 * time.Millisecond); return true })
				a.phoneRosterNow(m)
				if b := a.net.phoneNames[l.id]; b.KeptBy != c.keptBy || l.phoneItems(t)[0].Device != c.made {
					t.Fatalf("taken: %+v", b)
				}
				return
			}
			waitFor(t, a, "pixel kept here", func() bool { b := a.net.phoneNames[l.id]; return b.KeptBy == self && b.Key == now && b.Name == "pixel" })
			if d := l.phoneItems(t)[0].Device; d != self {
				t.Fatalf("the key says it was made by %s", d)
			}
		})
	}
}

// With Settings closed meanwhile no code shows, so a notice says where
// they are: the phone's tunnels are dead until it has them.
func TestANewPhoneKeyWithSettingsClosed(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	a.handle(NetworkPhoneNewKey{ID: l.id})
	answerAll(t, "Give pixel a new key?", a)
	a.remove(a.paneOf(KindSettings))
	l.says(t, a, "pixel's new codes didn't show", "Show the codes again…")
	if a.net.adding != nil {
		t.Fatal("the codes show")
	}

	// Closed with more phones waiting, it names those too.
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.net.phoneList.queue = []phoneNew{{id: "1", name: "tablet"}, {id: "2", name: "watch"}}
	a.remove(a.paneOf(KindSettings))
	l.says(t, a, "The new codes of tablet and watch didn't show", "Show the codes again…")
}

// The codes shown go as another kakel removes their phone, and the
// next phone's show.
func TestTheNextPhonesCodesShowAsThoseShownGo(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	key, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	tablet := network.NewID()
	if _, err := l.m.AddPhone(t.Context(), l.admin, tablet, "tablet", key.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the tablet", func() bool { return len(a.st.Network.Phones) == 2 })
	a.handle(NetworkPhoneCodes{ID: l.id})
	waitFor(t, a, "pixel's codes", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Step == 1 })
	a.net.phoneList.queue = []phoneNew{{id: tablet, name: "tablet", private: HidePhoneText("x"), public: key.PublicKey().Bytes()}}
	if err := l.m.RemovePhone(t.Context(), l.admin, l.id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the tablet's codes", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Title == "tablet's new codes" })
}

// Show the codes again asks to unlock secrets that only a passphrase
// opens, and opens no page when the answer is no.
func TestPhoneCodesAgainAsksToUnlock(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	if err := a.secrets.AddPassphrase("correct horse"); err != nil {
		t.Fatal(err)
	}
	a.handle(LockSecrets{})
	a.ring.Lock()
	keyFile := ""
	for _, k := range a.secrets.Keys() {
		if k.KeyFile != "" {
			keyFile = k.KeyFile
		}
	}
	if err := os.Rename(keyFile, keyFile+".gone"); err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkPhoneCodes{ID: l.id})
	answer(t, a, "Unlock your secrets", false)
	waitFor(t, a, "a moment", func() bool { time.Sleep(100 * time.Millisecond); return true })
	if a.net.adding != nil || a.st.Network.PhoneAdd != nil || !a.secrets.Locked() {
		t.Fatal("refused, the page opened all the same")
	}
	a.handle(NetworkPhoneCodes{ID: l.id})
	answer(t, a, "Unlock your secrets", true, "correct horse")
	waitFor(t, a, "the codes", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Step == 1 })
}

// A relay whose clock is ahead tells of one handshake again and again:
// it stays one, and ticks no code.
func TestAHandshakeFromAClockAheadIsOne(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	p, _ := a.net.roster.Phone(l.id)
	now := time.Now()
	st := []relay.PhoneStatus{{ID: l.id, Key: phoneKeyText(p.WireGuard), Handshake: now.Add(time.Hour).Unix()}}
	addr := a.net.roster.Relays[0].Address
	first := a.phoneStatus(addr, st, now)
	a.showNetwork()
	row := a.st.Network.Phones[0].Handshake
	if row.After(time.Now()) {
		t.Fatalf("the row says %v, which is to come", row)
	}
	known := a.net.phoneList.shakes[l.id][addr]
	again := a.phoneStatus(addr, st, now.Add(time.Minute))
	if again[0].Handshake != first[0].Handshake || again[0].Handshake > known {
		t.Fatal("one handshake looks newer the second time")
	}
	a.showNetwork()
	if got := a.st.Network.Phones[0].Handshake; !got.Equal(row) {
		t.Fatalf("the row went from %v to %v with no new handshake", row, got)
	}

	// The phone comes in at picard after. Home tells of its old one again,
	// and the row stays with picard.
	later := now.Add(5 * time.Minute)
	a.phoneStatus(l.picard, []relay.PhoneStatus{{ID: l.id, Key: phoneKeyText(p.WireGuard), Handshake: later.Unix()}}, later)
	a.phoneStatus(addr, st, later.Add(15*time.Second))
	if s := a.net.phoneList.seen[l.id]; s.Relay != l.picard {
		t.Fatalf("an old handshake took the row back: %+v", s)
	}

	// A relay whose clock is set back still tells its newest.
	set := later.Add(time.Minute)
	a.phoneStatus(l.picard, []relay.PhoneStatus{{ID: l.id, Key: phoneKeyText(p.WireGuard), Handshake: set.Add(24 * time.Hour).Unix()}}, set)
	set = set.Add(2 * time.Minute)
	a.phoneStatus(l.picard, []relay.PhoneStatus{{ID: l.id, Key: phoneKeyText(p.WireGuard), Handshake: set.Unix()}}, set)
	if s := a.net.phoneList.seen[l.id]; s.At != set.Unix() {
		t.Fatalf("after the clock was set back the row stays at %v, not %v", s.At, set.Unix())
	}
}

// A phone with no key, or a short one, as a newer kakel may write it, can
// be asked about.
func TestAskToRemoveAPhoneWithAnOddKey(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	for _, key := range [][]byte{nil, {1, 2}} {
		a.net.roster.Phones[0].WireGuard = key
		a.handle(NetworkPhoneRemove{ID: l.id})
		answer(t, a, "Remove pixel from Home?", false)
	}
}

// Two kakels on one folder don't share the file a new one is written to.
func TestPhonesSeenIsWrittenOnItsOwn(t *testing.T) {
	l := startLostPhone(t)
	a := l.a
	if err := os.Mkdir(filepath.Join(a.net.m.Dir, phonesSeenFile+".new"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := phoneSeen{Key: "k", Relay: "r", Handshake: 5}
	a.net.phoneList.seen = map[string]phoneSeen{l.id: want}
	a.savePhoneSeen(time.Now())
	if got := onDisk(a)[l.id]; got != want {
		t.Fatalf("on disk: %+v", got)
	}
}
