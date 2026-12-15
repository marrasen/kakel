//go:build !js

package relay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/webtest"
	"github.com/marrasen/kakel/network"
)

// phonePageResp fetches url through the phone and wants the status
// code; it is the response, its body read.
func phonePageResp(t *testing.T, ph *wgphone.Phone, url string, code int) (*http.Response, string) {
	t.Helper()
	r, err := ph.HTTP(10 * time.Second).Get(url)
	if err != nil {
		t.Fatalf("%s: %v", url, err)
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != code {
		t.Fatalf("%s: %s, not %d:\n%s", url, r.Status, code, b)
	}
	return r, string(b)
}

// phonePage fetches url through the phone, wants the status code, and is
// the body.
func phonePage(t *testing.T, ph *wgphone.Phone, url string, code int) string {
	t.Helper()
	_, b := phonePageResp(t, ph, url, code)
	return b
}

// pageNet is a carryNet whose roster names this relay Home and lists a
// second relay, picard, that runs WireGuard, with an entry for each
// state a row of the start page can be in.
type pageNet struct {
	*carryNet
	picardKey [32]byte
	ph        *wgphone.Phone
	desk      *fakeKakel
}

// The entries pageNet adds beside T3 Code and SSH on the desktop.
const (
	awayAt      = "10.98.99.3:8000"
	awaySSHAt   = "10.98.99.3:22"
	oldAt       = "10.98.99.4:8000"
	elsewhereAt = "10.98.99.5:3773"
)

func newPageNet(t *testing.T) *pageNet {
	t.Helper()
	n := &pageNet{carryNet: newCarryNet(t)}
	_, n.picardKey = wgKey(t)
	pin := make([]byte, 32)
	_, _ = rand.Read(pin)
	n.push(func(r *network.Roster) {
		r.Relays[0].WireGuard.Name = "Home"
		r.Relays = append(r.Relays, network.Relay{Address: "picard.example.net:7443", Pin: pin,
			WireGuard: &network.RelayWG{Key: n.picardKey[:], Port: 51820, Name: "picard"}})
		r.PhoneAddrs = append(r.PhoneAddrs,
			network.PhoneAddr{Addr: netip.MustParseAddrPort(awayAt), Device: n.server.dev.ID, Port: "Files", Name: "files.nas.kakel", Via: [][]byte{n.key[:]}},
			network.PhoneAddr{Addr: netip.MustParseAddrPort(awaySSHAt), Device: n.server.dev.ID, Port: "SSH", Via: [][]byte{n.key[:]}},
			network.PhoneAddr{Addr: netip.MustParseAddrPort(oldAt), Device: n.laptop.dev.ID, Port: "Notes", Via: [][]byte{n.key[:]}},
			network.PhoneAddr{Addr: netip.MustParseAddrPort(elsewhereAt), Device: n.desktop.dev.ID, Port: "Builds", Via: [][]byte{n.picardKey[:]}})
	})
	n.desk = n.kakel(n.desktop, true, "")
	n.kakel(n.laptop, false, "")
	n.ph = n.up(n.pixel)
	if err := n.ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	return n
}

// rowOf is the <li> of the start page's row for the address at.
func rowOf(t *testing.T, page, at string) string {
	t.Helper()
	ip, port, _ := net.SplitHostPort(at)
	re := regexp.MustCompile(`(?s)<li data-state="[a-z]+" data-addr="` + regexp.QuoteMeta(ip) + `" data-port="` + port + `".*?</li>`)
	row := re.FindString(page)
	if row == "" {
		t.Fatalf("no row for %s in:\n%s", at, page)
	}
	return row
}

// The start page lists exactly the live map entries, each with its
// address and a state said in words as well as by its dot: green for a
// kakel on this relay that takes phones, away, too old, and grey for
// what only another relay carries. It names the relay, says the DNS
// names only with names on, and has one script, the fix-a-link box's,
// which its policy allows by hash, and nothing from anywhere else.
func TestWGStartPage(t *testing.T) {
	n := newPageNet(t)
	r, page := phonePageResp(t, n.ph, "http://10.98.99.1/", http.StatusOK)
	if !strings.Contains(page, "<h1>You're in through Home</h1>") {
		t.Fatalf("the start page doesn't name the relay:\n%s", page)
	}
	for _, c := range []struct{ at, state, words string }{
		{t3At, "on", "Ready"},
		{sshAt, "on", "Ready"},
		{awayAt, "away", "Its kakel isn't on this relay now"},
		{awaySSHAt, "away", "Its kakel isn't on this relay now"},
		{oldAt, "old", "Its kakel is too old for phones"},
		{elsewhereAt, "elsewhere", "Only through picard"},
	} {
		row := rowOf(t, page, c.at)
		if !strings.Contains(row, `data-state="`+c.state+`"`) || !strings.Contains(row, `<span class="state">`+c.words+`</span>`) {
			t.Errorf("the row for %s isn't %s, %q:\n%s", c.at, c.state, c.words, row)
		}
	}
	if got := strings.Count(page, "<li data-state="); got != 6 {
		t.Errorf("%d rows, not the 6 live entries:\n%s", got, page)
	}
	if !strings.Contains(rowOf(t, page, t3At), `<a href="http://10.98.99.2:3773/">10.98.99.2:3773</a>`) {
		t.Errorf("T3 Code's row has no link to it:\n%s", rowOf(t, page, t3At))
	}
	if strings.Contains(rowOf(t, page, elsewhereAt), "<a ") {
		t.Errorf("a row this relay doesn't carry has a link:\n%s", rowOf(t, page, elsewhereAt))
	}
	if !strings.Contains(rowOf(t, page, sshAt), "<code>ssh user@10.98.99.2</code>") {
		t.Errorf("SSH's row doesn't say how to reach it:\n%s", rowOf(t, page, sshAt))
	}
	if strings.Contains(page, "files.nas.kakel") || strings.Contains(page, "Private DNS") {
		t.Errorf("names shown with names off:\n%s", page)
	}

	// One script, inline, its hash in the policy, which allows nothing
	// else: no source from anywhere, no form sent.
	policy := r.Header.Get("Content-Security-Policy")
	scripts := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindAllStringSubmatch(page, -1)
	if len(scripts) != 1 || strings.Count(strings.ToLower(page), "<script") != 1 {
		t.Fatalf("the start page has %d scripts, not one:\n%s", len(scripts), page)
	}
	sum := sha256.Sum256([]byte(scripts[0][1]))
	if !strings.Contains(policy, "script-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"';") {
		t.Errorf("the policy %q doesn't allow the page's script by its hash", policy)
	}
	for _, want := range []string{"default-src 'none'", "form-action 'none'", "base-uri 'none'"} {
		if !strings.Contains(policy, want) {
			t.Errorf("the policy %q lacks %q", policy, want)
		}
	}
	if strings.Contains(policy, "unsafe") || strings.Contains(policy, "http") {
		t.Errorf("the policy %q lets more in", policy)
	}
	if strings.Contains(page, " src=") || strings.Contains(page, "<link") {
		t.Errorf("the start page loads something:\n%s", page)
	}
	// The box sends nothing even should its script fail: its field has
	// no name, and the form starts hidden.
	input := regexp.MustCompile(`<input [^>]*>`).FindString(page)
	if !strings.HasPrefix(input, `<input id="link" type="url"`) || strings.Contains(input, "name=") ||
		!strings.Contains(page, `<form id="fix-form" novalidate hidden>`) {
		t.Errorf("the fix-a-link form could send its link:\n%s", page)
	}

	// With names on, the rows say their names.
	n.push(func(r *network.Roster) { r.PhoneNames = true })
	page = phonePage(t, n.ph, "http://10.98.99.1/", http.StatusOK)
	if row := rowOf(t, page, awayAt); !strings.Contains(row, "files.nas.kakel") {
		t.Errorf("with names on, the row doesn't say its name:\n%s", row)
	}
	if !strings.Contains(page, "Private DNS") {
		t.Errorf("with names on, the page doesn't say Private DNS stops them:\n%s", page)
	}
	// Any path comes back to the start page; nothing but reading is
	// taken.
	if got := phonePage(t, n.ph, "http://10.98.99.1/anything", http.StatusOK); !strings.Contains(got, "You're in through Home") {
		t.Errorf("another path said:\n%s", got)
	}
	resp, err := n.ph.HTTP(5*time.Second).Post("http://10.98.99.1/", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("a POST to the start page: %s", resp.Status)
	}
	// Other ports of the relay's own address: a reset.
	resetSoon(t, n.ph, "10.98.99.1:443")
	resetSoon(t, n.ph, "10.98.99.1:53")
}

// Each reason a phone can't be carried has its page, on the entry's own
// port, status 503 and no script; SSH and ports nothing is mapped at get
// a reset. The offline page says when its kakel was last seen; the "not
// carried here" page names the tunnel of the relay that carries it.
func TestWGOfflinePages(t *testing.T) {
	n := newPageNet(t)
	// nas comes and goes, so the relay has seen it.
	nas := n.kakel(n.server, true, "")
	nas.stop()
	waitFor(t, func() bool {
		s, _ := n.running()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.controls[n.server.dev.ID] == nil
	})
	for _, c := range []struct{ at, words string }{
		{awayAt, "Files at 10.98.99.3:8000 can't be reached: its kakel isn't on this relay now."},
		{awayAt, "Last seen less than a minute ago."},
		{oldAt, "Notes at 10.98.99.4:8000 can't be reached: its kakel is too old for phones."},
		{elsewhereAt, "Builds at 10.98.99.5:3773 can't be reached: this relay, Home, doesn't carry it."},
		{elsewhereAt, "In the WireGuard app, turn on picard."},
	} {
		r, page := phonePageResp(t, n.ph, "http://"+c.at+"/some/page?x=1", http.StatusServiceUnavailable)
		if !strings.Contains(page, c.words) {
			t.Errorf("%s doesn't say %q:\n%s", c.at, c.words, page)
		}
		if strings.Contains(strings.ToLower(page), "<script") || strings.Contains(r.Header.Get("Content-Security-Policy"), "script-src") {
			t.Errorf("%s's page may run a script: %q\n%s", c.at, r.Header.Get("Content-Security-Policy"), page)
		}
		if !r.Close {
			t.Errorf("%s's page keeps its connection: the next request would not be decided afresh", c.at)
		}
	}
	resetSoon(t, n.ph, awaySSHAt)
	resetSoon(t, n.ph, "10.98.99.3:8001")

	// The kakel's own reasons.
	for _, c := range []struct{ why, words string }{
		{RefuseEverythingOff, "its kakel has Everything off."},
		{RefuseNotOffered, "its kakel no longer offers T3 Code."},
		{RefusePhoneNotIn, "its kakel doesn't know this phone."},
		{RefuseBusy, "its kakel is busy with other phones' connections."},
		{"<b>made up</b>", "its kakel said no: &lt;b&gt;made up&lt;/b&gt;."},
	} {
		why := c.why
		n.desk.mu.Lock()
		n.desk.answer = func(c *NetworkClient, ticket, phone, addr string) { _ = c.Refuse(context.Background(), ticket, why) }
		n.desk.mu.Unlock()
		if page := phonePage(t, n.ph, "http://"+t3At+"/", http.StatusServiceUnavailable); !strings.Contains(page, c.words) {
			t.Errorf("refused with %q, T3 Code's page doesn't say %q:\n%s", c.why, c.words, page)
		}
	}
	// The page is decided per connection: with the kakel saying yes
	// again, T3 Code answers.
	n.desk.mu.Lock()
	n.desk.answer = nil
	n.desk.mu.Unlock()
	if got := phoneGet(t, n.ph, "http://"+t3At+"/"); got != "T3 Code here" {
		t.Fatalf("T3 Code said %q", got)
	}
}

// ago says spans in plain words.
func TestAgo(t *testing.T) {
	for d, want := range map[time.Duration]string{
		10 * time.Second: "less than a minute ago",
		90 * time.Second: "a minute ago",
		12 * time.Minute: "12 minutes ago",
		70 * time.Minute: "an hour ago",
		5 * time.Hour:    "5 hours ago",
		72 * time.Hour:   "3 days ago",
	} {
		if got := ago(d); got != want {
			t.Errorf("ago(%v) = %q, not %q", d, got, want)
		}
	}
}

// phoneProxy is an HTTP proxy on 127.0.0.1 that sends every request
// through the phone's tunnel, so a browser sees what the phone's
// browser sees. It keeps every URL it was asked for.
type phoneProxy struct {
	addr string
	mu   sync.Mutex
	seen []string
}

func newPhoneProxy(t *testing.T, ph *wgphone.Phone) *phoneProxy {
	t.Helper()
	p := &phoneProxy{}
	rp := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL = r.In.URL
			r.Out.Host = r.In.Host
		},
		Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return ph.DialContext(ctx, network, addr)
		}},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, err.Error(), http.StatusBadGateway)
		},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.addr = ln.Addr().String()
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.seen = append(p.seen, r.URL.String())
		p.mu.Unlock()
		if r.Method == http.MethodConnect || !r.URL.IsAbs() {
			http.Error(w, "plain http only", http.StatusBadRequest)
			return
		}
		rp.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return p
}

func (p *phoneProxy) asked() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.seen...)
}

// browser is a headless Chrome whose every request goes through ph's
// tunnel, or a skip where there is no Chrome.
func browser(t *testing.T, ph *wgphone.Phone) (*webtest.Browser, *phoneProxy) {
	t.Helper()
	proxy := newPhoneProxy(t, ph)
	b, err := webtest.Start("--proxy-server=http://"+proxy.addr, "--proxy-bypass-list=<-loopback>")
	if errors.Is(err, webtest.ErrNoChrome) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b, proxy
}

// pageShot keeps a picture of the page where KAKEL_SHOTS names a folder.
func pageShot(t *testing.T, p *webtest.Page, name string) {
	t.Helper()
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name), p.PNG(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// pasteLink pastes link into the fix-a-link box and presses Open.
func pasteLink(t *testing.T, p *webtest.Page, link string) {
	t.Helper()
	p.Eval(`(function (l) { var i = document.getElementById("link"); i.value = l;
		document.getElementById("fix-form").requestSubmit(); })(`+jsString(link)+`)`, nil)
}

// jsString is s as a JavaScript string.
func jsString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

// scriptErrors fails t on the page's script errors and policy refusals.
// The stand-in T3 Code has no /pair, so its 404s are let be.
func scriptErrors(t *testing.T, p *webtest.Page) {
	t.Helper()
	for _, e := range append(p.Errors(), p.Console()...) {
		if strings.Contains(e, "Content Security Policy") || strings.Contains(e, "Refused") || strings.Contains(e, "Uncaught") {
			t.Errorf("the page said: %s", e)
		}
	}
}

// The fix-a-link box, in a real browser through the phone's tunnel: a
// pairing link naming the computer's own address opens at the service's
// address in the tunnel, matched by port, its path, query and # part
// kept exactly; with two services on the port, it offers both by name;
// with none, it says so. The link never reaches the relay: no request
// holds the token, and none goes to the computer's own address. The
// page's policy lets its script run, and its errors are none.
func TestWGFixALink(t *testing.T) {
	n := newPageNet(t)
	b, proxy := browser(t, n.ph)
	p := b.Open(t, "http://10.98.99.1/", 412, 915, 2, "")
	defer p.Close()
	p.Await("the start page, its box shown by its script", `document.getElementById("fix-form") && !document.getElementById("fix-form").hidden`, 20*time.Second)
	pageShot(t, p, "start-page.png")

	link := "http://192.168.50.104:3773/pair?mode=phone#token=abc%20def&x=1"
	pasteLink(t, p, link)
	want := "http://10.98.99.2:3773/pair?mode=phone#token=abc%20def&x=1"
	p.Await("the link opened at T3 Code's address in the tunnel", `location.href === `+jsString(want), 10*time.Second)
	for _, u := range proxy.asked() {
		if strings.Contains(u, "token") || strings.Contains(u, "192.168.50.104") {
			t.Errorf("a request carried the link: %s", u)
		}
	}
	scriptErrors(t, p)

	// Two services on 3773: the box offers both, by name and address.
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.MustParseAddrPort("10.98.99.6:3773"), Device: n.laptop.dev.ID,
			Port: "T3 Code", Name: "t3.laptop.kakel", Via: [][]byte{n.key[:]}})
		r.PhoneNames = true
	})
	p.Call("Page.navigate", map[string]any{"url": "http://10.98.99.1/"}, nil)
	p.Await("the start page again", `document.querySelectorAll("li[data-port]").length === 7 && !document.getElementById("fix-form").hidden`, 20*time.Second)
	pasteLink(t, p, "192.168.50.104:3773/pair#token=abc")
	p.Await("both choices", `document.querySelectorAll("#fix-out a").length === 2`, 5*time.Second)
	var choices []struct{ Href, Text string }
	p.Eval(`Array.from(document.querySelectorAll("#fix-out a")).map(a => ({Href: a.href, Text: a.textContent}))`, &choices)
	if len(choices) != 2 || choices[0].Href != "http://10.98.99.2:3773/pair#token=abc" || choices[0].Text != "T3 Code · 10.98.99.2:3773" ||
		choices[1].Href != "http://10.98.99.6:3773/pair#token=abc" || choices[1].Text != "T3 Code · 10.98.99.6:3773 (t3.laptop.kakel)" {
		t.Errorf("the choices: %+v", choices)
	}
	var said string
	p.Eval(`document.querySelector("#fix-out p").textContent`, &said)
	if said != "More than one service uses port 3773. Which one is it?" {
		t.Errorf("the box said %q", said)
	}
	p.Eval(`document.getElementById("fix").scrollIntoView()`, nil)
	pageShot(t, p, "fix-a-link-choices.png")

	// None: the box says so. A port only another relay carries counts as
	// none here, and so does SSH's.
	for _, l := range []string{"http://192.168.50.104:9999/x", "http://192.168.50.104:22/", "https://nas.lan/pair"} {
		pasteLink(t, p, l)
		p.Await("the box to say nothing uses the port", `document.querySelector("#fix-out p") && document.querySelector("#fix-out p").textContent.startsWith("Nothing this relay carries uses port")`, 5*time.Second)
	}
	pasteLink(t, p, "not a link at all")
	p.Await("the box to say it's no link", `document.querySelector("#fix-out p").textContent.startsWith("That doesn’t look like a link")`, 5*time.Second)
	pasteLink(t, p, "ftp://192.168.50.104:3773/x")
	p.Await("the box to say http only", `document.querySelector("#fix-out p").textContent === "This box opens http and https links only."`, 5*time.Second)
	for _, u := range proxy.asked() {
		if strings.Contains(u, "token") || strings.Contains(u, "192.168.50.104") || strings.Contains(u, "nas.lan") {
			t.Errorf("a request carried a link: %s", u)
		}
	}
	scriptErrors(t, p)
}

// The offline pages in a browser, for a picture of each.
func TestWGOfflinePageShots(t *testing.T) {
	if os.Getenv("KAKEL_SHOTS") == "" {
		t.Skip("set KAKEL_SHOTS to a folder for pictures of the pages")
	}
	n := newPageNet(t)
	b, _ := browser(t, n.ph)
	for name, at := range map[string]string{"offline-page.png": awayAt, "not-carried-page.png": elsewhereAt, "too-old-page.png": oldAt} {
		p := b.Open(t, "http://"+at+"/", 412, 915, 2, "")
		p.Await("the page", `document.querySelector("h1") !== null`, 20*time.Second)
		pageShot(t, p, name)
		p.Close()
	}
}
