//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/network"
)

// kakelAt is the hub's address for kakel's page in kakelNet.
const kakelAt = "10.98.100.1"

// kakelNet is a carryNet whose hub shows kakel at kakelAt, and whose phone
// pixel may use the desktop and the server there, and has the address in
// its tunnel. The desktop's kakel takes the page's streams and echoes
// them; the laptop's is on the hub, too old for the page.
type kakelNet struct {
	*carryNet
	ph *wgphone.Phone
	// sign signs a web client as kakel's release key would.
	sign ed25519.PrivateKey
	// zipped is the hub's own web client, of the files files.
	zipped []byte
	files  map[string][]byte
	desk   *fakeKakel
	// streams counts the page's streams the desktop brought.
	streams *sync.WaitGroup
}

// pageFiles are a web client's files, as the real one's are named.
func pageFiles(t testing.TB, say string) map[string][]byte {
	t.Helper()
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{
		indexName: []byte(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>kakel</title>
<link rel="stylesheet" href="page.css">
</head>
<body><p id="say">` + say + `</p><script src="start.js"></script></body>
</html>
`),
		"page.css": []byte("body { margin: 0; }\n"),
		"start.js": []byte("document.documentElement.dataset.started = '1';\n"),
		execName:   []byte("// runs it\n"),
		wasmName:   packed(t, wasmIn),
		"icon.png": icon.Bytes(),
	}
}

func newKakelNet(t *testing.T) *kakelNet {
	t.Helper()
	return newKakelNetRouting(t, kakelAt+"/32")
}

// newKakelNetRouting is newKakelNet with the phone's code sending allowed
// into the tunnel beside the services' range, as its code holds kakelAt/32.
func newKakelNetRouting(t *testing.T, allowed string) *kakelNet {
	t.Helper()
	n := &kakelNet{carryNet: newCarryNet(t), streams: &sync.WaitGroup{}}
	_, n.sign, _ = ed25519.GenerateKey(nil)
	n.files = pageFiles(t, "own")
	n.zipped = n.signedBundle(t, n.files)
	s, _ := n.running()
	s.splice.key = n.sign.Public().(ed25519.PublicKey)
	s.clients.bundle = func() ([]byte, []byte, bool) { return n.zipped, n.sigOf(t, n.zipped), true }
	n.push(func(r *network.Roster) {
		r.KakelHubs = []network.KakelHub{{Hub: r.Relays[0].Address, Addr: netip.MustParseAddr(kakelAt)}}
		r.Phones[0].Kakel = &network.PhoneKakel{Devices: []string{n.desktop.dev.ID, n.server.dev.ID}, NoPIN: true}
	})
	n.pixel.also = ", " + allowed
	n.desk = n.kakelSaying(n.desktop, true, "", "&page=1")
	n.desk.answer = func(c *NetworkClient, ticket, phone, addr string) {
		if addr != PageAddr {
			_ = c.Refuse(context.Background(), ticket, "not a page's knock")
			return
		}
		stream, err := c.Accept(context.Background(), ticket, "phone")
		if err != nil {
			return
		}
		n.streams.Add(1)
		defer n.streams.Done()
		_, _ = io.Copy(stream, stream)
		_ = stream.Close()
	}
	n.kakel(n.laptop, true, "")
	n.ph = n.up(n.pixel)
	if err := n.ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	return n
}

// signedBundle is a bundle of files, signed by n's key.
func (n *kakelNet) signedBundle(t testing.TB, files map[string][]byte) []byte {
	t.Helper()
	zipped, _ := made(t, files)
	return zipped
}

// sigOf is n's signature of the bundle zipped, as gunimsign writes it.
func (n *kakelNet) sigOf(t testing.TB, zipped []byte) []byte {
	t.Helper()
	b, err := OpenBundle(zipped)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(n.sign, b.Manifest)) + "\n")
}

// pageURL is path on kakel's page.
func pageURL(path string) string { return "http://" + kakelAt + path }

// pageWS opens the WebSocket at path on kakel's page through ph, from the
// page's own origin unless origin says another, "" for none.
func pageWS(t *testing.T, ph *wgphone.Phone, path, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := http.Header{}
	if origin != "" {
		h.Set("Origin", origin)
	}
	return websocket.Dial(ctx, "ws://"+kakelAt+path, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{DialContext: ph.DialContext}},
		HTTPHeader: h,
	})
}

// closedAs waits for the hub to close ws, and is the close's code and
// reason.
func closedAs(t *testing.T, ws *websocket.Conn) (websocket.StatusCode, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _, err := ws.Read(ctx)
	var ce websocket.CloseError
	if !errors.As(err, &ce) {
		t.Fatalf("not closed by the hub: %v", err)
	}
	return ce.Code, ce.Reason
}

// The hub shows kakel at its own address: the client's first file, never
// kept, naming the others by the bundle's hash, which are kept for good,
// and none of it in another page's frame.
func TestKakelPageServesTheClient(t *testing.T) {
	n := newKakelNet(t)
	hash := BundleHash(n.zipped)
	r, page := phonePageResp(t, n.ph, pageURL("/"), http.StatusOK)
	for k, want := range map[string]string{
		"Cache-Control":   "no-store",
		"X-Frame-Options": "DENY",
		"Content-Type":    "text/html; charset=utf-8",
	} {
		if got := r.Header.Get(k); got != want {
			t.Errorf("%s: %q, not %q", k, got, want)
		}
	}
	policy := r.Header.Get("Content-Security-Policy")
	for _, want := range []string{"frame-ancestors 'none'", "base-uri 'self'", "connect-src 'self' ws://" + kakelAt, "script-src 'self' 'wasm-unsafe-eval'"} {
		if !strings.Contains(policy, want) {
			t.Errorf("the policy has no %s: %s", want, policy)
		}
	}
	sum := func(b []byte) string {
		s := sha256.Sum256(b)
		return "sha256-" + base64.StdEncoding.EncodeToString(s[:])
	}
	for _, want := range []string{
		`<base href="/c/` + hash + `/">`,
		`src="start.js" integrity="` + sum(n.files["start.js"]) + `"`,
		`href="page.css" integrity="` + sum(n.files["page.css"]) + `"`,
		`&#34;client.wasm&#34;:&#34;` + sum(wasmIn) + `&#34;`,
		`<p id="say">own</p>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the first file has no %s:\n%s", want, page)
		}
	}
	r, js := phonePageResp(t, n.ph, pageURL("/c/"+hash+"/start.js"), http.StatusOK)
	if js != string(n.files["start.js"]) || r.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("start.js: %q, %s", js, r.Header.Get("Cache-Control"))
	}
	// Unpacked by the client on its way, as a browser does.
	if wasm := phonePage(t, n.ph, pageURL("/c/"+hash+"/client.wasm"), http.StatusOK); wasm != string(wasmIn) {
		t.Errorf("client.wasm is %d bytes, not %d", len(wasm), len(wasmIn))
	}
	for _, path := range []string{"/c/" + hash + "/index.html", "/c/" + strings.Repeat("0", 64) + "/start.js", "/c/" + hash + "/nothing.js", "/other"} {
		phonePage(t, n.ph, pageURL(path), http.StatusNotFound)
	}
	// Another name for the address is a page elsewhere, pointed here.
	if code, _ := askAs(t, n.ph, kakelAt+":80", "kakel.example.net"); code != http.StatusMisdirectedRequest {
		t.Errorf("another host: %d", code)
	}
}

// A hub that isn't ticked answers nothing at the page's address, and a
// ticked one nothing at another hub's, nor to a phone without kakel.
func TestKakelPageIsOnlyWhereTicked(t *testing.T) {
	// The phone sends all of the range, where its code sends one address:
	// the hub refuses the rest itself.
	n := newKakelNetRouting(t, network.KakelRange)
	phonePage(t, n.ph, pageURL("/"), http.StatusOK)
	refused := func(what, at string) {
		t.Helper()
		start := time.Now()
		c, err := n.ph.Dial("tcp", at, 5*time.Second)
		if err == nil {
			_ = c.Close()
			t.Errorf("%s: %s answered", what, at)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: no reset, but %v after %v", what, err, d)
		}
	}
	refused("another hub's address", "10.98.100.2:80")
	refused("another port", kakelAt+":443")
	n.push(func(r *network.Roster) { r.KakelHubs[0].Off = true })
	refused("unticked", kakelAt+":80")
	n.push(func(r *network.Roster) {
		r.KakelHubs[0].Off = false
		r.Phones[0].Kakel = nil
	})
	refused("a phone without kakel", kakelAt+":80")
	n.logs.await(t, 5*time.Second, "the phone doesn't open kakel in its browser")
	n.logs.await(t, 5*time.Second, "this hub doesn't show kakel")
}

// A hub without a web client of its own, that no computer gave one, says
// so plainly, and logs it.
func TestKakelPageWithoutAClient(t *testing.T) {
	n := newKakelNet(t)
	s, _ := n.running()
	s.clients.bundle = func() ([]byte, []byte, bool) { return nil, nil, false }
	page := phonePage(t, n.ph, pageURL("/"), http.StatusServiceUnavailable)
	if !strings.Contains(page, "This hub has no web client to open kakel with.") || !strings.Contains(page, "Update kakel on the hub to a released version.") {
		t.Errorf("the page:\n%s", page)
	}
	n.logs.await(t, 5*time.Second, "the hub has no web client for it: this hub's kakel was built without a web client, and none of your computers has given it one")
}

// GET /computers lists the computers the phone may use, by ID, with
// whether each is on the hub now and takes the page's streams.
func TestKakelPageListsTheComputers(t *testing.T) {
	n := newKakelNet(t)
	before := time.Now().UnixMilli()
	r, body := phonePageResp(t, n.ph, pageURL("/computers"), http.StatusOK)
	if r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("headers: %v", r.Header)
	}
	var got PageComputers
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Computers) != 2 {
		t.Fatalf("%s", body)
	}
	desk, server := got.Computers[0], got.Computers[1]
	if desk.ID != n.desktop.dev.ID || !desk.Online || !desk.Page || desk.Seen < before {
		t.Errorf("the desktop: %+v", desk)
	}
	if server.ID != n.server.dev.ID || server.Online || server.Page || server.Seen != 0 {
		t.Errorf("the server: %+v", server)
	}
	if strings.Contains(body, n.laptop.dev.ID) {
		t.Errorf("the laptop, which the phone may not use, is listed: %s", body)
	}
	// Gone, the desktop is listed with when it was here, and still as one
	// that takes the page.
	n.desk.stop()
	waitFor(t, func() bool {
		s, _ := n.running()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.controls[n.desktop.dev.ID] == nil
	})
	_ = json.Unmarshal([]byte(phonePage(t, n.ph, pageURL("/computers"), http.StatusOK)), &got)
	if d := got.Computers[0]; d.Online || !d.Page || d.Seen < before {
		t.Errorf("the desktop, gone: %+v", d)
	}
}

// /to/<device> carries the page's stream to the computer, knocked for with
// the address kakel, and back.
func TestKakelPageReachesAComputer(t *testing.T) {
	n := newKakelNet(t)
	ws, _, err := pageWS(t, n.ph, "/to/"+n.desktop.dev.ID, "http://"+kakelAt)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("serve's bytes")); err != nil {
		t.Fatal(err)
	}
	typ, b, err := ws.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || string(b) != "serve's bytes" {
		t.Fatalf("%v %q %v", typ, b, err)
	}
	k := n.desk.phoneKnocks()
	if len(k) != 1 || k[0].Phone != n.pixel.id || k[0].Addr != PageAddr {
		t.Errorf("the knocks: %+v", k)
	}
}

// Only the page itself opens a stream: another page's, or no page's, is
// refused before anything is knocked for.
func TestKakelPageRefusesAnotherPagesStream(t *testing.T) {
	n := newKakelNet(t)
	for _, origin := range []string{"", "http://evil.example.net", "http://10.98.100.2", "https://" + kakelAt} {
		_, r, err := pageWS(t, n.ph, "/to/"+n.desktop.dev.ID, origin)
		if err == nil || r == nil || r.StatusCode != http.StatusForbidden {
			t.Errorf("origin %q: %v", origin, err)
		}
	}
	if k := n.desk.phoneKnocks(); len(k) != 0 {
		t.Errorf("knocked: %+v", k)
	}
	n.logs.await(t, 5*time.Second, "another page opened it")
}

// A stream the hub can't open is closed with 4000 and a reason the page
// has words for.
func TestKakelPageSaysWhyAComputerIsOut(t *testing.T) {
	n := newKakelNet(t)
	reason := func(device string) string {
		t.Helper()
		ws, _, err := pageWS(t, n.ph, "/to/"+device, "http://"+kakelAt)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ws.CloseNow() }()
		code, why := closedAs(t, ws)
		if code != PageRefused {
			t.Errorf("%s: closed with %d %q", device, code, why)
		}
		return why
	}
	if got := reason(n.server.dev.ID); got != PageOffline {
		t.Errorf("the server, away: %q", got)
	}
	if got := reason(n.laptop.dev.ID); got != PageNotAllowed {
		t.Errorf("the laptop, not on the list: %q", got)
	}
	if got := reason(network.NewID()); got != PageNotAllowed {
		t.Errorf("one not in the network: %q", got)
	}
	n.push(func(r *network.Roster) {
		r.Phones[0].Kakel.Devices = append(r.Phones[0].Kakel.Devices, n.laptop.dev.ID)
	})
	if got := reason(n.laptop.dev.ID); got != PageOld {
		t.Errorf("the laptop, too old: %q", got)
	}
	for said, want := range map[string]string{
		RefusePhoneNotIn:    PageBehind,
		RefusePageNotListed: PageBehind,
		RefusePageHub:       PageBehind,
		RefuseEverythingOff: PageEverythingOff,
		RefuseBusy:          PageBusy,
		RefusePageOff:       PageNotAllowed,
		"something new":     PageNotAllowed,
	} {
		n.desk.mu.Lock()
		n.desk.answer = func(c *NetworkClient, ticket, _, _ string) { _ = c.Refuse(context.Background(), ticket, said) }
		n.desk.mu.Unlock()
		if got := reason(n.desktop.dev.ID); got != want {
			t.Errorf("refused as %q: %q, not %q", said, got, want)
		}
	}
	n.logs.await(t, 5*time.Second, "its kakel refused: "+RefuseEverythingOff)
	n.logs.await(t, 5*time.Second, "its kakel is too old for kakel's page")
}

// A new roster that unticks the hub, takes the computer off the phone's
// list, or removes the phone, ends its streams at once.
func TestKakelPageStreamsEndWithTheRoster(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(n *kakelNet, r *network.Roster)
	}{
		{"unticked", func(_ *kakelNet, r *network.Roster) { r.KakelHubs[0].Off = true }},
		{"off the list", func(n *kakelNet, r *network.Roster) { r.Phones[0].Kakel.Devices = []string{n.server.dev.ID} }},
		{"no kakel", func(_ *kakelNet, r *network.Roster) { r.Phones[0].Kakel = nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := newKakelNet(t)
			ws, _, err := pageWS(t, n.ph, "/to/"+n.desktop.dev.ID, "http://"+kakelAt)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.CloseNow() }()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := ws.Write(ctx, websocket.MessageBinary, []byte("hi")); err != nil {
				t.Fatal(err)
			}
			if _, _, err := ws.Read(ctx); err != nil {
				t.Fatal(err)
			}
			at := time.Now()
			n.push(func(r *network.Roster) { c.edit(n, r) })
			code, why := closedAs(t, ws)
			if code != PageRefused || why != PageNotAllowed {
				t.Errorf("closed with %d %q", code, why)
			}
			if d := time.Since(at); d > 3*time.Second {
				t.Errorf("ended after %v", d)
			}
			// The desktop's end of it ends too.
			done := make(chan struct{})
			go func() { n.streams.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("the desktop's stream is still open")
			}
		})
	}
}

// One phone holds WGPagePerPhone of the page's streams at most; past them
// it is told the hub is busy, and a stream it closes makes room.
func TestKakelPageStreamsHaveALimit(t *testing.T) {
	n := newKakelNet(t)
	var open []*websocket.Conn
	defer func() {
		for _, ws := range open {
			_ = ws.CloseNow()
		}
	}()
	for range WGPagePerPhone {
		ws, _, err := pageWS(t, n.ph, "/to/"+n.desktop.dev.ID, "http://"+kakelAt)
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, ws)
	}
	s, _ := n.running()
	w := s.wireGuard()
	waitFor(t, func() bool {
		w.carryMu.Lock()
		defer w.carryMu.Unlock()
		return w.pagesBy[n.pixel.id] == WGPagePerPhone
	})
	ws, _, err := pageWS(t, n.ph, "/to/"+n.desktop.dev.ID, "http://"+kakelAt)
	if err != nil {
		t.Fatal(err)
	}
	if code, why := closedAs(t, ws); code != PageRefused || why != PageBusy {
		t.Errorf("past the limit: %d %q", code, why)
	}
	_ = open[0].Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool {
		w.carryMu.Lock()
		defer w.carryMu.Unlock()
		return w.pagesBy[n.pixel.id] < WGPagePerPhone
	})
	ws, _, err = pageWS(t, n.ph, "/to/"+n.desktop.dev.ID, "http://"+kakelAt)
	if err != nil {
		t.Fatal(err)
	}
	open[0] = ws
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("room")); err != nil {
		t.Fatal(err)
	}
	if _, b, err := ws.Read(ctx); err != nil || string(b) != "room" {
		t.Errorf("after one closed: %q %v", b, err)
	}
}

// The start page has Open kakel for a phone the hub shows it to, and for
// no other.
func TestKakelStartPageOpensKakel(t *testing.T) {
	n := newKakelNet(t)
	link := `<a class="open" href="http://` + kakelAt + `/">Open kakel</a>`
	if page := phonePage(t, n.ph, "http://10.98.99.1/", http.StatusOK); !strings.Contains(page, link) {
		t.Errorf("no Open kakel:\n%s", page)
	}
	n.push(func(r *network.Roster) { r.KakelHubs[0].Off = true })
	if page := phonePage(t, n.ph, "http://10.98.99.1/", http.StatusOK); strings.Contains(page, `class="open"`) {
		t.Errorf("Open kakel on an unticked hub:\n%s", page)
	}
}

// A computer gives the hub a newer kakel's web client, which the page then
// shows; an older one, or one not signed, it doesn't take.
func TestKakelPageShowsTheNewestClient(t *testing.T) {
	n := newKakelNet(t)
	s, _ := n.running()
	s.clients.bundle = func() ([]byte, []byte, bool) { return n.zipped, n.sigOf(t, n.zipped), true }
	own, _ := s.ownClient()
	own.version = "v0.12.2-beta.40"
	c := n.client(n.desktop.key)
	older := n.signedBundle(t, pageFiles(t, "older"))
	if err := c.PutPageClient(ctx(t), older, string(n.sigOf(t, older)), "v0.12.2-beta.9"); err != nil {
		t.Fatal(err)
	}
	newer := n.signedBundle(t, pageFiles(t, "newer"))
	var st *NetStatusError
	if err := c.PutPageClient(ctx(t), newer, "", "v0.12.3"); !errors.As(err, &st) || st.Status != http.StatusUnprocessableEntity {
		t.Errorf("unsigned: %v", err)
	}
	if page := phonePage(t, n.ph, pageURL("/"), http.StatusOK); !strings.Contains(page, `<p id="say">own</p>`) {
		t.Errorf("before:\n%s", page)
	}
	if err := c.PutPageClient(ctx(t), newer, string(n.sigOf(t, newer)), "v0.12.3"); err != nil {
		t.Fatal(err)
	}
	page := phonePage(t, n.ph, pageURL("/"), http.StatusOK)
	if !strings.Contains(page, `<p id="say">newer</p>`) || !strings.Contains(page, pageDir(BundleHash(newer))) {
		t.Errorf("after:\n%s", page)
	}
	// The hub's own files are still there, for a page that loaded it.
	phonePage(t, n.ph, pageURL("/c/"+BundleHash(n.zipped)+"/start.js"), http.StatusOK)
	n.logs.await(t, 5*time.Second, "a web client for kakel's page from "+n.desktop.dev.ID+" was turned away")
	n.logs.await(t, 5*time.Second, "of kakel v0.12.3")
}

// A phone that reads the client slowly, and a stream that stays quiet, are
// each given longer than the start page's 10 seconds.
func TestKakelPageWaitsForASlowPhone(t *testing.T) {
	if testing.Short() {
		t.Skip("it waits 11 seconds")
	}
	n := newKakelNet(t)
	files := pageFiles(t, "large")
	large := make([]byte, 8<<20)
	_, _ = rand.Read(large)
	files[wasmName] = packed(t, large)
	n.zipped = n.signedBundle(t, files)
	s, _ := n.running()
	s.clients = pageClients{bundle: func() ([]byte, []byte, bool) { return n.zipped, n.sigOf(t, n.zipped), true }}
	ws, _, err := pageWS(t, n.ph, "/to/"+n.desktop.dev.ID, "http://"+kakelAt)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	resp, err := n.ph.HTTP(0).Get(pageURL("/c/" + BundleHash(n.zipped) + "/client.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	first := make([]byte, 64<<10)
	if _, err := io.ReadFull(resp.Body, first); err != nil {
		t.Fatal(err)
	}
	time.Sleep(11 * time.Second)
	rest, err := io.ReadAll(resp.Body)
	if err != nil || !bytes.Equal(append(first, rest...), large) {
		t.Errorf("the client read slowly: %d bytes, %v", len(first)+len(rest), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("still here")); err != nil {
		t.Fatal(err)
	}
	if _, b, err := ws.Read(ctx); err != nil || string(b) != "still here" {
		t.Errorf("the quiet stream: %q %v", b, err)
	}
}

func TestNewerVersion(t *testing.T) {
	order := []string{"dev-1234", "v0.12.2-beta.4", "v0.12.2-beta.35", "v0.12.2", "v0.12.10", "v1.0.0-alpha", "v1.0.0-alpha.1", "v1.0.0-beta", "v1.0.0"}
	for i, a := range order {
		for j, b := range order {
			if got := newerVersion(a, b); got != (i > j) {
				t.Errorf("%s newer than %s: %v", a, b, got)
			}
		}
	}
	for _, bad := range []string{"", "0.12.2", "v0.12", "v0.12.02", "v0.12.2-", "dev"} {
		if versionOK(bad) {
			t.Errorf("%q taken", bad)
		}
	}
}

// A browser loads the client from the page, each file checked by its hash
// under the page's policy, and keeps the client's files: opened again, it
// fetches the first file alone.
func TestKakelPageInABrowser(t *testing.T) {
	n := newKakelNet(t)
	files := map[string][]byte{
		"page.css": nil,
		"start.js": nil,
	}
	for name := range files {
		b, err := os.ReadFile(filepath.Join("..", "webclient", name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = b
	}
	index, err := os.ReadFile(filepath.Join("..", "webclient", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	files[indexName] = index
	// The smallest module there is, and a stand-in for Go's runner that
	// marks the page as it runs it.
	files[wasmName] = packed(t, []byte("\x00asm\x01\x00\x00\x00"))
	files[execName] = []byte(`window.Go = function () {
  this.importObject = {};
  this.run = function () { document.documentElement.dataset.ran = "1"; return new Promise(function () {}); };
};
`)
	files["icon.png"] = pageFiles(t, "")["icon.png"]
	n.zipped = n.signedBundle(t, files)
	s, _ := n.running()
	s.clients = pageClients{bundle: func() ([]byte, []byte, bool) { return n.zipped, n.sigOf(t, n.zipped), true }}
	b, proxy := browser(t, n.ph)
	for try := range 2 {
		p := b.Open(t, pageURL("/"), 400, 800, 1, "")
		p.Await("the client to run", `document.documentElement.dataset.ran === "1"`, 20*time.Second)
		scriptErrors(t, p)
		p.Close()
		if try == 0 {
			continue
		}
		hash := BundleHash(n.zipped)
		got := map[string]int{}
		for _, u := range proxy.asked() {
			got[strings.TrimPrefix(u, pageURL(pageDir(hash)))]++
		}
		if got[pageURL("/")] != 2 || got["client.wasm"] != 1 || got["wasm_exec.js"] != 1 || got["start.js"] != 1 {
			t.Errorf("what the browser fetched: %v", proxy.asked())
		}
	}
	if slices.ContainsFunc(proxy.asked(), func(u string) bool { return strings.Contains(u, "/to/") }) {
		t.Error("the stand-in opened a stream")
	}
	// A client that isn't the one the first file names doesn't run.
	own, _ := s.ownClient()
	sum := sha256.Sum256(wasmIn)
	own.index = bytes.Replace(own.index, []byte(s.pageFile(own.b.Hash, "client.wasm").sri), []byte("sha256-"+base64.StdEncoding.EncodeToString(sum[:])), 1)
	p := b.Open(t, pageURL("/"), 400, 800, 1, "")
	p.Await("the page to say the download failed", `document.getElementById("title").textContent === "Download failed"`, 20*time.Second)
	var ran bool
	p.Eval(`document.documentElement.dataset.ran === "1"`, &ran)
	if ran {
		t.Error("a client of another hash ran")
	}
	p.Close()
}
