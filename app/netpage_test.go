package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
)

// pageRoster is phoneRoster with kakel on pixel: it may use this kakel, has a
// browser for Home, which is ticked, and picard, which isn't.
func pageRoster(t *testing.T) (phoneRoster, ed25519.PublicKey) {
	t.Helper()
	p := newPhoneRoster()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	home := netip.MustParseAddr("10.98.100.1")
	p.r.KakelHubs = []network.KakelHub{{Hub: "home:7443", Addr: home}, {Hub: "picard:7443", Addr: netip.MustParseAddr("10.98.100.2"), Off: true}}
	p.r.Phones[0].Kakel = &network.PhoneKakel{Devices: []string{p.self},
		Keys: []network.PhoneBrowser{{Hub: home, Key: pub, Browser: "Firefox on Android", At: 1}}, NoPIN: true}
	return p, pub
}

// Each of the knock's checks refuses on its own, against the roster this
// kakel holds, in words the hub knows.
func TestPageCheck(t *testing.T) {
	p, _ := pageRoster(t)
	check := func(r *network.Roster, pin []byte, on bool, phone string) (string, phoneWhy) {
		return pageCheck(r, p.self, pin, on, phone)
	}
	if hub, why := check(p.r, p.home, true, p.pixel); why != "" || hub != "home:7443" {
		t.Fatalf("pixel through Home: %q, %q", hub, why)
	}
	for name, c := range map[string]struct {
		r     func(r *network.Roster)
		pin   []byte
		on    bool
		phone string
		want  phoneWhy
	}{
		"a phone not in the roster":      {phone: network.NewID(), want: phoneNotIn},
		"a phone without kakel":          {r: func(r *network.Roster) { r.Phones[0].Kakel = nil }, want: pageNotListed},
		"another computer only":          {r: func(r *network.Roster) { r.Phones[0].Kakel.Devices = []string{p.other} }, want: pageNotListed},
		"no computer":                    {r: func(r *network.Roster) { r.Phones[0].Kakel.Devices = nil }, want: pageNotListed},
		"a hub not in the roster":        {pin: p.fake, want: pageHubNot},
		"a hub not in it, phone refused": {pin: p.fake, r: func(r *network.Roster) { r.Phones[0].Kakel.Devices = nil }, want: pageNotListed},
		"a hub unticked":                 {pin: p.picard, want: pageHubNot},
		"a hub never ticked":             {pin: p.old, want: pageHubNot},
		"Everything off":                 {on: false, want: phoneEverythingOff},
	} {
		next := p.r.Next()
		r := &next
		r.Phones = slices.Clone(r.Phones)
		r.Phones[0].Kakel = p.r.Phones[0].Kakel.Clone()
		if c.r != nil {
			c.r(r)
		}
		pin, phone := c.pin, c.phone
		if pin == nil {
			pin = p.home
		}
		if phone == "" {
			phone = p.pixel
		}
		on := c.on || name != "Everything off"
		if _, why := check(r, pin, on, phone); why != c.want {
			t.Errorf("%s: %q, want %q", name, why, c.want)
		}
	}
}

// A browser's PIN is remembered for 15 minutes after it was last in, and
// while it is in; a new PIN forgets it.
func TestPagePINRemembered(t *testing.T) {
	now := time.Now()
	g := &pageDoor{now: func() time.Time { return now }}
	b := pageBrowser{"pixel", "key"}
	salt, other := []byte("salt"), []byte("other")
	if g.remembered(b, salt, now) {
		t.Fatal("never given, remembered")
	}
	g.remember(b, salt, now)
	if !g.remembered(b, salt, now.Add(pageRemembers-time.Second)) || g.remembered(b, salt, now.Add(pageRemembers)) {
		t.Fatal("not remembered for 15 minutes from when it was given")
	}
	if g.remembered(b, other, now) || g.remembered(pageBrowser{"pixel", "another key"}, salt, now) {
		t.Fatal("remembered for another PIN, or another browser")
	}
	c := &serve.Client{}
	g.in = map[*serve.Client]pageBrowser{c: b}
	g.took[b].open++
	now = now.Add(time.Hour)
	if !g.remembered(b, salt, now) {
		t.Fatal("in for an hour, forgotten")
	}
	g.gone(c)
	if !g.remembered(b, salt, now.Add(pageRemembers-time.Second)) || g.remembered(b, salt, now.Add(pageRemembers)) {
		t.Fatal("not remembered for 15 minutes from when it left")
	}
}

// fakeKnock is a hub's answer to one knock: the stream's far end, as the
// phone's page holds it, or why it was refused.
type fakeKnock struct {
	conn    chan net.Conn
	refused chan string
}

func (k *fakeKnock) Accept(ctx context.Context, ticket, from string) (net.Conn, error) {
	a, b := tcpPairOf()
	if a == nil {
		return nil, errors.New("no connection on 127.0.0.1")
	}
	k.conn <- a
	return b, nil
}

func (k *fakeKnock) Refuse(ctx context.Context, ticket, why string) error {
	k.refused <- why
	return nil
}

// tcpPairOf is both ends of a connection on 127.0.0.1, nil for none.
func tcpPairOf() (net.Conn, net.Conn) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil
	}
	defer func() { _ = ln.Close() }()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		return nil, nil
	}
	b, err := ln.Accept()
	if err != nil {
		_ = a.Close()
		return nil, nil
	}
	return a, b
}

// pageTest is a laptop with its hub, and a server kakel that serves its
// network, with the phone pixel, which may use it through Home, and a browser
// of it.
type pageTest struct {
	l       netLaptop
	srv     *app
	phone   string
	hub     string
	pin     []byte
	at      netip.Addr
	browser ssh.Signer
	pub     ed25519.PublicKey
	said    *syncLog
}

func newPageTest(t *testing.T) *pageTest {
	t.Helper()
	phoneLog.mu.Lock()
	phoneLog.last, phoneLog.since, phoneLog.n, phoneLog.held = nil, time.Time{}, 0, false
	phoneLog.mu.Unlock()
	said := &syncLog{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	l := startNetLaptop(t)
	srv := netApp(t)
	dir := testhome.Dir(t)
	srv.serving.hostKey, srv.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	var out bytes.Buffer
	srv.out = &out
	t.Cleanup(func() { _ = srv.stopServing() })
	l.joined(t, srv, network.RoleServer)
	if err := srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	wg, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	p, err := l.m.AddPhone(ctx, l.admin, network.NewID(), "pixel", wg.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	r, err := l.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	pt := &pageTest{l: l, srv: srv, phone: p.ID, hub: r.Relays[0].Address, pin: r.Relays[0].Pin, said: said}
	if pt.at, err = l.m.TickKakelHub(ctx, l.admin, pt.hub, true); err != nil {
		t.Fatal(err)
	}
	if err := l.m.SetPhoneUse(ctx, l.admin, p.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pt.pub = pub
	if pt.browser, err = ssh.NewSignerFromKey(priv); err != nil {
		t.Fatal(err)
	}
	pt.addBrowser(t)
	if err := l.m.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the server to know the phone's name", func() bool {
		return pt.srv.net.cur.Load().Phones()[p.ID].Name == "pixel"
	}, srv)
	return pt
}

func (pt *pageTest) addBrowser(t *testing.T) {
	t.Helper()
	b := network.PhoneBrowser{Hub: pt.at, Key: pt.pub, Browser: "Firefox on Android", At: time.Now().UnixMilli()}
	if err := pt.l.m.AddPhoneBrowser(t.Context(), pt.l.admin, pt.phone, b); err != nil {
		t.Fatal(err)
	}
	pt.caughtUp(t)
}

// caughtUp waits for the server to hold the laptop's roster, and its records.
func (pt *pageTest) caughtUp(t *testing.T) {
	t.Helper()
	newest, err := pt.l.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the server to take the roster", func() bool {
		r, err := pt.srv.net.m.Roster()
		return err == nil && r.Version >= newest.Version
	}, pt.srv)
}

// knock knocks the server for the page as Home, and returns the page's end of
// the stream, or why it was refused.
func (pt *pageTest) knock(t *testing.T) (net.Conn, string) {
	t.Helper()
	k := &fakeKnock{conn: make(chan net.Conn, 1), refused: make(chan string, 1)}
	behind := make(chan struct{})
	close(behind)
	pt.srv.pageKnocked(pt.srv.ctx, pt.srv.net.cur.Load(), pageHub{knock: k, addr: pt.hub, pin: pt.pin}, "ticket", pt.phone, behind)
	select {
	case c := <-k.conn:
		t.Cleanup(func() { _ = c.Close() })
		return c, ""
	case why := <-k.refused:
		return nil, why
	case <-time.After(15 * time.Second):
		t.Fatal("the knock was neither taken nor refused")
	}
	return nil, ""
}

// dial is the page signing in through Home, giving pin where it is asked
// for. It returns the window, what was asked, and why not.
func (pt *pageTest) dial(t *testing.T, pin string) (*serve.Window, []serve.PhoneSays, error) {
	t.Helper()
	host, err := pt.srv.net.cur.Load().HostSigner()
	if err != nil {
		t.Fatal(err)
	}
	var asked []serve.PhoneSays
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// On a goroutine of its own: what the server asks of the program as it
	// lets a client in is run here meanwhile.
	type dialed struct {
		w   *serve.Window
		err error
	}
	knocked := make(chan net.Conn, 1)
	refused := make(chan string, 1)
	got := make(chan dialed, 1)
	go func() {
		w, err := serve.Dial(ctx, serve.DialConfig{
			Addr: "pixel's page",
			Reach: func(ctx context.Context) (net.Conn, error) {
				select {
				case c := <-knocked:
					return c, nil
				case why := <-refused:
					return nil, errors.New(why)
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			},
			Keys:    []ssh.Signer{pt.browser},
			HostKey: ssh.FixedHostKey(host.PublicKey()),
			Phone: func(ask serve.PhoneSays) (string, error) {
				asked = append(asked, ask)
				return pin, nil
			},
		})
		got <- dialed{w, err}
	}()
	c, why := pt.knock(t)
	if why != "" {
		refused <- why
	} else {
		knocked <- c
	}
	var d dialed
	waitAll(t, "the page to sign in", func() bool {
		select {
		case d = <-got:
			return true
		default:
			return false
		}
	}, pt.srv)
	if d.err == nil {
		t.Cleanup(func() { _ = d.w.Close() })
	}
	return d.w, asked, d.err
}

// in waits for the phone's browser to be among those connected, by its name.
func (pt *pageTest) in(t *testing.T, n int) {
	t.Helper()
	waitAll(t, "the phone among those connected", func() bool {
		got := 0
		for _, c := range pt.srv.serving.clients {
			if c.Phone.ID == pt.phone && pt.srv.clientListed(c) == "pixel" && pt.srv.clientFrom(c) == "your network" {
				got++
			}
		}
		return got == n
	}, pt.srv)
}

// ends waits for w to be sent away, told why.
func (pt *pageTest) ends(t *testing.T, w *serve.Window, what, why string) {
	t.Helper()
	done := make(chan struct{})
	go func() { _ = w.Wait(); close(done) }()
	waitAll(t, what, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}, pt.srv)
	if w.Going() != why {
		t.Errorf("%s: told %q, want %q", what, w.Going(), why)
	}
}

// pageRefused reports whether err says want.
func pageRefused(err error, want serve.PhoneSays) bool {
	r, ok := errors.AsType[*serve.PhoneRefusedError](err)
	return ok && r.Says == want
}

// The goal of #596, with the real hub's roster and a fake hub knocking: the
// phone's browser signs in with its key, then the PIN, and is let in as the
// user's own computer is; and each change of the roster that no longer allows
// it ends what is open at once.
func TestThePhonesPageAtTheComputersDoor(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the relay must run as a normal user")
	}
	pt := newPageTest(t)
	ctx := t.Context()
	l, phone := pt.l, pt.phone

	// A PIN asked for and not chosen lets nobody in.
	if _, _, err := pt.dial(t, "123456"); !pageRefused(err, serve.PhoneSays{Word: serve.PhoneUnpaired}) {
		t.Fatalf("with no PIN chosen: %v", err)
	}
	if err := l.m.SetPhonePIN(ctx, l.admin, phone, "123456"); err != nil {
		t.Fatal(err)
	}
	pt.caughtUp(t)
	if _, asked, err := pt.dial(t, ""); !pageRefused(err, serve.PhoneSays{Word: serve.PhonePIN, N: 5}) ||
		!slices.Equal(asked, []serve.PhoneSays{{Word: serve.PhonePIN, N: 5}}) {
		t.Fatalf("no PIN given: %v, asked %v", err, asked)
	}
	if _, _, err := pt.dial(t, "000000"); !pageRefused(err, serve.PhoneSays{Word: serve.PhonePIN, N: 4}) {
		t.Fatalf("a wrong PIN: %v", err)
	}
	w, _, err := pt.dial(t, "123456")
	if err != nil {
		t.Fatal(err)
	}
	pt.in(t, 1)
	// The PIN once taken isn't asked again while it is in, nor for 15
	// minutes after.
	w2, asked, err := pt.dial(t, "")
	if err != nil || len(asked) != 0 {
		t.Fatalf("a second connection: %v, asked %v", err, asked)
	}
	pt.in(t, 2)

	// The browser's key taken off ends both.
	if err := l.m.RemovePhoneBrowser(ctx, l.admin, phone, pt.pub); err != nil {
		t.Fatal(err)
	}
	pt.ends(t, w, "the browser removed", serve.GoingKicked)
	pt.ends(t, w2, "its other connection", serve.GoingKicked)
	if _, _, err := pt.dial(t, ""); !pageRefused(err, serve.PhoneSays{Word: serve.PhoneUnpaired}) {
		t.Fatalf("a removed browser: %v", err)
	}
	pt.addBrowser(t)

	// A new PIN, and the browser asks for it.
	w, asked, err = pt.dial(t, "")
	if err != nil || len(asked) != 0 {
		t.Fatalf("back within 15 minutes: %v, asked %v", err, asked)
	}
	if err := l.m.SetPhonePIN(ctx, l.admin, phone, "654321"); err != nil {
		t.Fatal(err)
	}
	pt.ends(t, w, "a new PIN", serve.GoingKicked)
	if _, _, err := pt.dial(t, "123456"); !pageRefused(err, serve.PhoneSays{Word: serve.PhonePIN, N: 4}) {
		t.Fatalf("the old PIN: %v", err)
	}
	w, _, err = pt.dial(t, "654321")
	if err != nil {
		t.Fatal(err)
	}

	// This computer unticked from the phone's.
	if err := l.m.SetPhoneUse(ctx, l.admin, phone, false, []string{l.m.Info.Device}); err != nil {
		t.Fatal(err)
	}
	pt.ends(t, w, "this computer unticked", serve.GoingKicked)
	pt.caughtUp(t)
	if _, why := pt.knock(t); why != string(pageNotListed) {
		t.Fatalf("knocked, unticked: %q", why)
	}
	if err := l.m.SetPhoneUse(ctx, l.admin, phone, true, nil); err != nil {
		t.Fatal(err)
	}
	pt.caughtUp(t)

	// The hub unticked.
	if w, _, err = pt.dial(t, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := l.m.TickKakelHub(ctx, l.admin, pt.hub, false); err != nil {
		t.Fatal(err)
	}
	pt.ends(t, w, "the hub unticked", serve.GoingKicked)
	pt.caughtUp(t)
	if _, why := pt.knock(t); why != string(pageHubNot) {
		t.Fatalf("knocked through an unticked hub: %q", why)
	}
	if _, err := l.m.TickKakelHub(ctx, l.admin, pt.hub, true); err != nil {
		t.Fatal(err)
	}
	pt.caughtUp(t)

	// A lock, from another computer, comes with a sync.
	if w, _, err = pt.dial(t, ""); err != nil {
		t.Fatal(err)
	}
	if err := l.m.LockPhone(phone); err != nil {
		t.Fatal(err)
	}
	if err := l.m.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	pt.ends(t, w, "a lock", serve.GoingKicked)
	if _, asked, err := pt.dial(t, "654321"); !pageRefused(err, serve.PhoneSays{Word: serve.PhoneLocked}) || len(asked) != 0 {
		t.Fatalf("locked: %v, asked %v", err, asked)
	}
	if err := l.m.UnlockPhone(phone); err != nil {
		t.Fatal(err)
	}
	if err := l.m.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the unlock", func() bool {
		locked, err := pt.srv.net.cur.Load().PhoneLocked(phone)
		return err == nil && !locked
	}, pt.srv)

	// Everything off.
	if w, _, err = pt.dial(t, ""); err != nil {
		t.Fatal(err)
	}
	if err := pt.srv.stopServing(); err != nil {
		t.Fatal(err)
	}
	pt.ends(t, w, "Everything off", serve.GoingStopped)
	if _, why := pt.knock(t); why != string(phoneEverythingOff) {
		t.Fatalf("knocked with Everything off: %q", why)
	}
	if err := pt.srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}

	// The phone removed.
	if w, _, err = pt.dial(t, ""); err != nil {
		t.Fatal(err)
	}
	if err := l.m.RemovePhone(ctx, l.admin, phone); err != nil {
		t.Fatal(err)
	}
	pt.ends(t, w, "the phone removed", serve.GoingKicked)
	pt.caughtUp(t)
	if _, why := pt.knock(t); why != string(phoneNotIn) {
		t.Fatalf("knocked for a removed phone: %q", why)
	}

	// The Window Log said each, and no PIN or key.
	said := pt.said.String()
	for _, line := range []string{"pixel is in, through the hub at", "a wrong PIN for pixel (", "ended pixel (", "refused pixel (", "pixel left"} {
		if !strings.Contains(said, line) {
			t.Errorf("the Window Log never said %q", line)
		}
	}
	for _, secret := range []string{"123456", "654321", "000000", string(ssh.MarshalAuthorizedKey(pt.browser.PublicKey()))[12:40]} {
		if strings.Contains(said, secret) {
			t.Errorf("the Window Log said %q", secret)
		}
	}
}

// Wrong PINs counted by the computer make the phone wait, over its
// connections: a wait asks for no PIN.
func TestThePhonesPageWaitsAfterWrongPINs(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the relay must run as a normal user")
	}
	pt := newPageTest(t)
	if err := pt.l.m.SetPhonePIN(t.Context(), pt.l.admin, pt.phone, "123456"); err != nil {
		t.Fatal(err)
	}
	pt.caughtUp(t)
	// Side by side, as a page's connections to one computer may be: a
	// wrong PIN never lets anything in, so nothing is asked of the program.
	host, err := pt.srv.net.cur.Load().HostSigner()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { errs[i] = pt.wrongPIN(t, host.PublicKey()) })
	}
	wg.Wait()
	for i, err := range errs {
		if r, ok := errors.AsType[*serve.PhoneRefusedError](err); !ok || r.Says.Word != serve.PhonePIN {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	if _, _, err := pt.dial(t, "000000"); !pageRefused(err, serve.PhoneSays{Word: serve.PhoneWait, N: 60}) {
		t.Fatalf("the fifth: %v", err)
	}
	if _, asked, err := pt.dial(t, "123456"); !pageWaits(err) || len(asked) != 0 {
		t.Fatalf("in the wait: %v, asked %v", err, asked)
	}
}

// pageWaits reports whether err says to wait, for a minute at most.
func pageWaits(err error) bool {
	r, ok := errors.AsType[*serve.PhoneRefusedError](err)
	return ok && r.Says.Word == serve.PhoneWait && r.Says.N > 0 && r.Says.N <= 60
}

// wrongPIN signs in with a wrong PIN, from any goroutine, and says why it was
// refused.
func (pt *pageTest) wrongPIN(t *testing.T, host ssh.PublicKey) error {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	k := &fakeKnock{conn: make(chan net.Conn, 1), refused: make(chan string, 1)}
	behind := make(chan struct{})
	close(behind)
	pt.srv.pageKnocked(pt.srv.ctx, pt.srv.net.cur.Load(), pageHub{knock: k, addr: pt.hub, pin: pt.pin}, "ticket", pt.phone, behind)
	w, err := serve.Dial(ctx, serve.DialConfig{
		Addr: "pixel's page",
		Reach: func(ctx context.Context) (net.Conn, error) {
			select {
			case c := <-k.conn:
				return c, nil
			case why := <-k.refused:
				return nil, errors.New(why)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Keys:    []ssh.Signer{pt.browser},
		HostKey: ssh.FixedHostKey(host),
		Phone:   func(serve.PhoneSays) (string, error) { return "000000", nil },
	})
	if err == nil {
		_ = w.Close()
		return errors.New("a wrong PIN got in")
	}
	return err
}

// A terminal the page opens through the door goes in that phone's own hidden
// window here, the one the roster names it by: serve says which phone from
// the sign-in, and the page finds it again by it.
func TestATerminalThroughThePhonesDoorIsInItsWindow(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the relay must run as a normal user")
	}
	pt := newPageTest(t)
	if err := pt.l.m.AskPhonePIN(t.Context(), pt.l.admin, pt.phone, false); err != nil {
		t.Fatal(err)
	}
	pt.caughtUp(t)
	shown, hidden := countWindows(t, pt.srv)
	front := pt.srv.cur
	w, _, err := pt.dial(t, "")
	if err != nil {
		t.Fatal(err)
	}
	pt.in(t, 1)
	// named comes on a goroutine of the session's, as it is said.
	opened, named := make(chan error, 1), make(chan string, 1)
	go func() {
		sess, err := w.Open(80, 24, func(at serve.Attached) { named <- at.ID })
		if err == nil {
			t.Cleanup(func() { _ = sess.Close() })
		}
		opened <- err
	}()
	var err2 error
	id := ""
	waitAll(t, "the page's terminal to open", func() bool {
		select {
		case err2 = <-opened:
			opened = nil
		case id = <-named:
		default:
		}
		return opened == nil && (err2 != nil || id != "")
	}, pt.srv)
	if err2 != nil {
		t.Fatal(err2)
	}
	var win *ownWin
	waitAll(t, "the terminal in a window", func() bool {
		win = pt.srv.ownerOf(id)
		return id != "" && pt.srv.opening == 0 && win != nil && !win.gone
	}, pt.srv)
	if want := (serve.Phone{ID: pt.phone, Name: "pixel"}); win == front || !win.hidden || win.phone != want || *hidden != 1 || *shown != 0 {
		t.Fatalf("it opened in window %d, hidden %v, for %+v, after %d windows opened hidden and %d shown", win.id, win.hidden, win.phone, *hidden, *shown)
	}
	// What is open is said as the window draws, which nothing does here.
	pt.srv.publish()
	waitAll(t, "the page to hear whose window it is in", func() bool {
		o, ok := w.OpenNamed(id)
		return ok && o.Phone == pt.phone
	}, pt.srv)
}
