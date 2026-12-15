//go:build !js

package relay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

// pageNet is a carryNet whose roster calls this relay home.example.net
// and lists a second relay, picard, that runs WireGuard, with an entry for each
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
		r.Relays[0].Address = "home.example.net:7443"
		r.Relays = append(r.Relays, network.Relay{Address: "picard.example.net:7443", Pin: pin,
			WireGuard: &network.RelayWG{Key: n.picardKey[:], Port: 51820}})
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
	if !strings.Contains(page, "<h1>You're in through home</h1>") {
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
	// An address no relay carries says so.
	n.push(func(r *network.Roster) { r.PhoneAddrs[len(r.PhoneAddrs)-1].Via = nil })
	if row := rowOf(t, phonePage(t, n.ph, "http://10.98.99.1/", http.StatusOK), elsewhereAt); !strings.Contains(row, `<span class="state">No relay carries it now</span>`) {
		t.Errorf("the row of an address no relay carries:\n%s", row)
	}
	// Any path comes back to the start page; nothing but reading is
	// taken.
	if got := phonePage(t, n.ph, "http://10.98.99.1/anything", http.StatusOK); !strings.Contains(got, "You're in through home") {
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

// The addresses httpsNet adds.
const (
	routerAt  = "10.98.99.2:8443" // the desktop's, speaks HTTPS
	consoleAt = "10.98.99.8:80"   // the desktop's, speaks HTTPS
	plainAt   = "10.98.99.9:8443" // the desktop's, doesn't
	olderAt   = "10.98.99.6:8443" // an older kakel's
)

// httpsNet is a pageNet whose desktop says Router and Console speak HTTPS,
// and whose laptop runs a kakel from before it could be asked: its control
// socket says phones=1 alone, and it takes a question for a knock.
func httpsNet(t *testing.T) (n *pageNet, olderAsked *atomic.Int32) {
	t.Helper()
	n = newPageNet(t)
	n.push(func(r *network.Roster) {
		for at, port := range map[string]string{routerAt: "Router", consoleAt: "Console", plainAt: "Plain"} {
			r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.MustParseAddrPort(at), Device: n.desktop.dev.ID, Port: port, Via: [][]byte{n.key[:]}})
		}
		r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.MustParseAddrPort(olderAt), Device: n.laptop.dev.ID, Port: "Older", Via: [][]byte{n.key[:]}})
	})
	n.desk.mu.Lock()
	n.desk.https = []string{routerAt, consoleAt}
	n.desk.mu.Unlock()

	srv, addr := n.running()
	c := &NetworkClient{Addr: addr, Pin: srv.Pin(), Key: n.laptop.key}
	if err := c.setup(); err != nil {
		t.Fatal(err)
	}
	ws, err := c.dialer.open(t.Context(), c.wsTo(netControl+"?phones=1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow(); c.Close() })
	olderAsked = &atomic.Int32{}
	go func() {
		for {
			_, b, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			if strings.Contains(string(b), `"knock"`) {
				olderAsked.Add(1)
			}
		}
	}()
	waitFor(t, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		ctl := srv.controls[n.laptop.dev.ID]
		return ctl != nil && ctl.phones
	})
	return n, olderAsked
}

// A port its kakel offers at 443 has an https link on the start page,
// whatever port phones reach it at; every other has http, an older
// kakel's too, which is never asked. A kakel's word goes for its own ports
// alone, and puts nothing else on the page.
func TestWGStartPageHTTPS(t *testing.T) {
	n, olderAsked := httpsNet(t)
	links := func(page string, want map[string]string) {
		t.Helper()
		for at, url := range want {
			if row := rowOf(t, page, at); !strings.Contains(row, `<a href="`+url+`">`) {
				t.Errorf("the row for %s doesn't link %s:\n%s", at, url, row)
			}
		}
	}
	plain := map[string]string{routerAt: "http://10.98.99.2:8443/", consoleAt: "http://10.98.99.8/", plainAt: "http://10.98.99.9:8443/",
		t3At: "http://10.98.99.2:3773/", olderAt: "http://10.98.99.6:8443/", awayAt: "http://10.98.99.3:8000/"}
	said := maps.Clone(plain)
	said[routerAt], said[consoleAt] = "https://10.98.99.2:8443/", "https://10.98.99.8:80/"

	links(phonePage(t, n.ph, "http://10.98.99.1/", http.StatusOK), said)
	n.desk.mu.Lock()
	asked := slices.Sorted(slices.Values(n.desk.asked))
	// Now it says more than it may: other kakels' addresses, one only
	// another relay carries, and things that are no address.
	n.desk.https = append(n.desk.https, olderAt, awayAt, elsewhereAt, "javascript:alert(1)", `"><script>evil()</script>`)
	n.desk.mu.Unlock()
	if want := slices.Sorted(slices.Values([]string{t3At, routerAt, consoleAt, plainAt})); !slices.Equal(asked, want) {
		t.Errorf("the desktop was asked about %q, not its own %q", asked, want)
	}
	page := phonePage(t, n.ph, "http://10.98.99.1/", http.StatusOK)
	links(page, said)
	if strings.Contains(page, "evil") || strings.Contains(page, "javascript:") || strings.Count(page, `data-https="1"`) != 2 {
		t.Errorf("the kakel's answer reached the page:\n%s", page)
	}

	// One that doesn't answer holds the page up for a moment only.
	n.desk.mu.Lock()
	n.desk.silent = true
	n.desk.mu.Unlock()
	start := time.Now()
	links(phonePage(t, n.ph, "http://10.98.99.1/", http.StatusOK), plain)
	if took := time.Since(start); took > wgAskLimit+3*time.Second {
		t.Errorf("the page took %v with a kakel that doesn't answer", took)
	}
	if olderAsked.Load() != 0 || len(n.desk.phoneKnocks()) != 0 {
		t.Errorf("the start page knocked the older kakel %d times, the desktop %d", olderAsked.Load(), len(n.desk.phoneKnocks()))
	}
}

// The fix-a-link box opens a service that speaks HTTPS by https, and takes
// a link to port 443 for one, as that is its port on its own computer.
func TestWGFixALinkHTTPS(t *testing.T) {
	n, _ := httpsNet(t)
	b, _ := browser(t, n.ph)
	p := b.Open(t, "about:blank", 412, 915, 2, "")
	defer p.Close()
	openStart(p, 10)
	for _, c := range []struct {
		link, port string
		want       []string
	}{
		{"https://192.168.1.1/pair?x=1#token=a%20b", "443", []string{"https://10.98.99.2:8443/pair?x=1#token=a%20b", "https://10.98.99.8:80/pair?x=1#token=a%20b"}},
		{"http://192.168.1.1:8443/pair", "8443", []string{"https://10.98.99.2:8443/pair", "http://10.98.99.6:8443/pair", "http://10.98.99.9:8443/pair"}},
	} {
		pasteLink(t, p, c.link)
		boxSays(t, p, "More than one service uses port "+c.port+". Which one is it?")
		var got []string
		for _, x := range boxChoices(p) {
			got = append(got, x.Href)
		}
		slices.Sort(got)
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: the choices %q, not %q", c.link, got, c.want)
		}
	}
	scriptErrors(t, p)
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
		{elsewhereAt, "Builds at 10.98.99.5:3773 can't be reached: this relay, home, doesn't carry it."},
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

// askAs asks the phone's address at for its page under the Host host,
// and is the status and the body.
func askAs(t *testing.T, ph *wgphone.Phone, at, host string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+at+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	r, err := ph.HTTP(10 * time.Second).Do(req)
	if err != nil {
		t.Fatalf("%s as %s: %v", at, host, err)
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return r.StatusCode, string(b)
}

// A page answers only its own address and name. Any other host, as of a
// page on the internet whose DNS points at the tunnel, gets 421 and
// nothing about the network; the log says it was refused, not the name.
func TestWGPageHosts(t *testing.T) {
	n := newPageNet(t)
	const away80 = "10.98.99.7:80"
	const filesWiki80 = "10.98.99.3:80"
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.MustParseAddrPort(away80), Device: n.server.dev.ID,
			Port: "Wiki", Name: "wiki.nas.kakel", Via: [][]byte{n.key[:]}},
			// Shares Files' address, and so its name.
			network.PhoneAddr{Addr: netip.MustParseAddrPort(filesWiki80), Device: n.server.dev.ID, Port: "Wiki", Via: [][]byte{n.key[:]}})
	})
	for _, c := range []struct {
		at   string
		code int
		ok   []string
		bad  []string
	}{
		{"10.98.99.1:80", http.StatusOK,
			[]string{"10.98.99.1", "10.98.99.1:80", "start.kakel", "start.kakel:80", "Start.Kakel", "start.kakel.", "start.kakel.:80"},
			[]string{"evil.example", "evil.example:80", "10.98.99.1:8080", "10.98.99.2", "start.kakel.evil.example", "files.nas.kakel", "localhost"}},
		{awayAt, http.StatusServiceUnavailable,
			[]string{awayAt, "files.nas.kakel:8000", "files.nas.kakel.:8000"},
			[]string{"evil.example:8000", "10.98.99.3", "files.nas.kakel", "start.kakel", "10.98.99.1", oldAt}},
		{away80, http.StatusServiceUnavailable,
			[]string{"10.98.99.7", away80, "wiki.nas.kakel", "wiki.nas.kakel:80"},
			[]string{"evil.example", "files.nas.kakel", "10.98.99.1"}},
		{filesWiki80, http.StatusServiceUnavailable,
			[]string{"10.98.99.3", "files.nas.kakel", "files.nas.kakel:80"},
			[]string{"evil.example", "wiki.nas.kakel", "files.nas.kakel:8000"}},
		{elsewhereAt, http.StatusServiceUnavailable, []string{elsewhereAt}, []string{"evil.example:3773"}},
	} {
		for _, host := range c.ok {
			if code, page := askAs(t, n.ph, c.at, host); code != c.code || !strings.Contains(page, "<h1>") {
				t.Errorf("%s asked as %s: %d, not %d:\n%s", c.at, host, code, c.code, page)
			}
		}
		for _, host := range c.bad {
			if code, page := askAs(t, n.ph, c.at, host); code != http.StatusMisdirectedRequest || page != "That address isn't served here.\n" {
				t.Errorf("%s asked as %s: %d, not a bare 421:\n%s", c.at, host, code, page)
			}
		}
	}
	n.logs.await(t, time.Second, "refused phone "+network.IDPrefix(n.pixel.id), "request to 10.98.99.1:80: it asked for another host")
	if strings.Contains(n.logs.String(), "evil.example") {
		t.Errorf("the log repeats the host asked for:\n%s", n.logs.String())
	}
}

// A kakel that never answers a knock: the phone gets the page saying so
// before the stack resets the connection, with the limits as they are.
// SSH gets its reset.
func TestWGKakelNeverAnswers(t *testing.T) {
	n := newPageNet(t)
	n.desk.mu.Lock()
	n.desk.answer = func(*NetworkClient, string, string, string) {}
	n.desk.mu.Unlock()
	start := time.Now()
	r, err := n.ph.HTTP(WGHoldLimit + 10*time.Second).Get("http://" + t3At + "/")
	if err != nil {
		t.Fatalf("no page after %v: %v", time.Since(start), err)
	}
	defer func() { _ = r.Body.Close() }()
	page, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(page), "T3 Code at 10.98.99.2:3773 can't be reached: its kakel didn't answer.") {
		t.Fatalf("%s:\n%s", r.Status, page)
	}
	if took := time.Since(start); took < WGAnswerLimit {
		t.Errorf("the page came after %v, before the %v a kakel has", took, WGAnswerLimit)
	}
	n.logs.await(t, time.Second, "refused phone", t3At, "its kakel didn't answer", "answered with a page")
}

// A kakel that leaves the relay while it is knocked: the page says it
// isn't on the relay, last seen just now, not that it didn't answer.
func TestWGKakelLeavesDuringTheKnock(t *testing.T) {
	n := newPageNet(t)
	n.desk.mu.Lock()
	n.desk.answer = func(*NetworkClient, string, string, string) { n.desk.stop() }
	n.desk.mu.Unlock()
	page := phonePage(t, n.ph, "http://"+t3At+"/", http.StatusServiceUnavailable)
	if !strings.Contains(page, "its kakel isn't on this relay now.") || !strings.Contains(page, "Last seen less than a minute ago.") {
		t.Fatalf("T3 Code said:\n%s", page)
	}
	n.logs.await(t, time.Second, "refused phone", t3At, "its kakel left the relay", "answered with a page")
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
	p.Await("the page to stop moving", `document.getAnimations().length === 0`, 5*time.Second)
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

// boxSays waits until the fix-a-link box says text.
func boxSays(t *testing.T, p *webtest.Page, text string) {
	t.Helper()
	p.Await("the box to say "+text, `document.querySelector("#fix-out p") && document.querySelector("#fix-out p").textContent === `+jsString(text), 5*time.Second)
}

// boxChoices are the choices the box offers: each one's text, and its
// link, "" for one that can't be opened here.
func boxChoices(p *webtest.Page) (out []struct{ Text, Href string }) {
	p.Eval(`Array.from(document.querySelectorAll("#fix-out li")).map(li => ({Text: li.textContent, Href: li.querySelector("a") ? li.querySelector("a").href : ""}))`, &out)
	return out
}

// touchable wants every link sel finds at least 44 px high and wide, and
// to take a tap 21 px above and below its middle.
func touchable(t *testing.T, p *webtest.Page, sel string) {
	t.Helper()
	var small []string
	var n int
	p.Eval(`document.querySelectorAll(`+jsString(sel)+`).length`, &n)
	p.Eval(`Array.from(document.querySelectorAll(`+jsString(sel)+`)).filter(a => {
		a.scrollIntoView({block: "center"});
		var r = a.getBoundingClientRect(), x = r.left + r.width / 2, y = r.top + r.height / 2;
		return r.height < 44 || r.width < 44 || document.elementFromPoint(x, y - 21) !== a || document.elementFromPoint(x, y + 21) !== a;
	}).map(a => a.textContent + " " + a.getBoundingClientRect().width + " x " + a.getBoundingClientRect().height)`, &small)
	if n == 0 || len(small) != 0 {
		t.Errorf("of %d links %s, too small for a finger: %q", n, sel, small)
	}
}

// dark shows the page as in the browser's dark mode, or light.
func dark(p *webtest.Page, on bool) {
	v := "light"
	if on {
		v = "dark"
	}
	p.Call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": v}}}, nil)
}

// openStart opens the start page afresh and waits for its box and rows.
func openStart(p *webtest.Page, rows int) {
	p.Call("Page.navigate", map[string]any{"url": "about:blank"}, nil)
	p.Await("an empty page", `location.href === "about:blank"`, 10*time.Second)
	p.Call("Page.navigate", map[string]any{"url": "http://10.98.99.1/"}, nil)
	p.Await("the start page, its box shown by its script", fmt.Sprintf(`document.querySelectorAll("li[data-port]").length === %d &&
		document.getElementById("fix-form") && !document.getElementById("fix-form").hidden`, rows), 20*time.Second)
}

// The fix-a-link box, in a real browser through the phone's tunnel. A
// pairing link naming the computer's own address opens at once only when
// a single service in all has its port, also counting those this relay
// doesn't carry; with more, the box offers them all, the ones it can't
// open here without a link. A link naming an address or name of the map
// goes there or nowhere. The path, query and # part are kept exactly,
// and no request holds the token or goes to the computer's own address.
// The page's policy lets its script run, and its errors are none.
func TestWGFixALink(t *testing.T) {
	n := newPageNet(t)
	b, proxy := browser(t, n.ph)
	p := b.Open(t, "about:blank", 412, 915, 2, "")
	defer p.Close()
	openStart(p, 6)
	var wide int
	p.Eval(`document.documentElement.scrollWidth - document.documentElement.clientWidth`, &wide)
	if wide > 0 {
		t.Errorf("the start page is %d px wider than the phone", wide)
	}
	touchable(t, p, ".where a")
	p.Eval(`window.scrollTo(0, 0)`, nil)
	dark(p, false)
	pageShot(t, p, "start-page-light.png")
	dark(p, true)
	pageShot(t, p, "start-page-dark.png")
	dark(p, false)

	// T3 Code here and Builds, which only picard carries, share 3773: the
	// link may be meant for either, so it doesn't open by itself.
	const link = "http://192.168.50.104:3773/pair?mode=phone#token=abc%20def&x=1"
	const opened = "http://10.98.99.2:3773/pair?mode=phone#token=abc%20def&x=1"
	pasteLink(t, p, link)
	boxSays(t, p, "More than one service uses port 3773. Which one is it?")
	if got := boxChoices(p); len(got) != 2 || got[0].Href != opened || got[0].Text != "T3 Code · 10.98.99.2:3773" ||
		got[1].Href != "" || got[1].Text != "Builds · 10.98.99.5:3773 can’t be opened here: only through picard" {
		t.Errorf("the choices: %+v", got)
	}
	// A link that names Builds' own address is Builds', and not T3 Code's.
	pasteLink(t, p, "http://10.98.99.5:3773/pair#token=abc")
	boxSays(t, p, "Builds · 10.98.99.5:3773 can’t be opened here: only through picard.")
	// One that names a mapped address but no service there goes nowhere.
	pasteLink(t, p, "http://10.98.99.3:3773/pair#token=abc")
	boxSays(t, p, "Nothing at 10.98.99.3 uses port 3773. Check the link, or add the service on a kakel, in Settings › Network › Phone addresses.")
	// One that names T3 Code's opens it, whoever else has the port.
	pasteLink(t, p, opened)
	p.Await("the link that names T3 Code's address opened", `location.href === `+jsString(opened), 10*time.Second)
	scriptErrors(t, p)

	// Two here on 3773, one of them with a name, beside Builds.
	const laptopAt = "10.98.99.6:3773"
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.MustParseAddrPort(laptopAt), Device: n.laptop.dev.ID,
			Port: "T3 Code", Name: "t3.laptop.kakel", Via: [][]byte{n.key[:]}})
		r.PhoneNames = true
	})
	openStart(p, 7)
	pasteLink(t, p, "192.168.50.104:3773/pair#token=abc")
	boxSays(t, p, "More than one service uses port 3773. Which one is it?")
	if got := boxChoices(p); len(got) != 3 || got[0].Href != "http://10.98.99.2:3773/pair#token=abc" || got[1].Href != "" ||
		got[2].Href != "http://10.98.99.6:3773/pair#token=abc" || got[2].Text != "T3 Code · 10.98.99.6:3773 (t3.laptop.kakel)" {
		t.Errorf("the choices: %+v", got)
	}
	touchable(t, p, "#fix-out a")
	p.Eval(`document.getElementById("fix").scrollIntoView()`, nil)
	pageShot(t, p, "box-choices.png")
	dark(p, true)
	pageShot(t, p, "box-choices-dark.png")
	dark(p, false)

	// None: the box says so. SSH is no web page.
	for _, c := range []struct{ link, says string }{
		{"http://192.168.50.104:9999/x", "No service here uses port 9999. Check the link, or add the service on a kakel, in Settings › Network › Phone addresses."},
		{"https://nas.lan/pair", "No service here uses port 443. Check the link, or add the service on a kakel, in Settings › Network › Phone addresses."},
		{"http://10.98.99.2:22/", "SSH · 10.98.99.2:22 can’t be opened here: it’s SSH, not a web page."},
		{"not a link at all", "That doesn’t look like a link. Paste the whole link, starting with http://."},
		{"ftp://192.168.50.104:3773/x", "This box opens http and https links only."},
	} {
		pasteLink(t, p, c.link)
		boxSays(t, p, c.says)
		if strings.Contains(c.link, "9999") {
			p.Eval(`document.getElementById("fix").scrollIntoView()`, nil)
			pageShot(t, p, "box-none.png")
		}
	}
	// A name of the map leads to all its address's ports.
	const nas80 = "10.98.99.3:80"
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.MustParseAddrPort(nas80), Device: n.server.dev.ID,
			Port: "Wiki", Via: [][]byte{n.key[:]}})
	})
	openStart(p, 8)
	pasteLink(t, p, "http://files.nas.kakel/wiki#token=abc")
	p.Await("the link that names the NAS's other service opened", `location.href === "http://10.98.99.3/wiki#token=abc"`, 10*time.Second)
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = slices.DeleteFunc(r.PhoneAddrs, func(a network.PhoneAddr) bool { return a.Addr.String() == nas80 })
	})
	openStart(p, 7)
	// A name of the map picks its service.
	pasteLink(t, p, "http://T3.laptop.kakel:3773/pair#token=abc")
	p.Await("the link that names the laptop's service opened", `location.href === "http://10.98.99.6:3773/pair#token=abc"`, 10*time.Second)

	// With the port T3 Code's alone, the link opens by itself.
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = slices.DeleteFunc(r.PhoneAddrs, func(a network.PhoneAddr) bool {
			return a.Addr.String() == elsewhereAt || a.Addr.String() == laptopAt
		})
	})
	openStart(p, 5)
	// But not a link to an address or a name of the tunnel that is gone:
	// it was another computer's.
	for _, host := range []string{"10.98.99.6", "t3.laptop.kakel"} {
		pasteLink(t, p, "http://"+host+":3773/pair#token=abc")
		boxSays(t, p, "No service here is at "+host+" now. Check the link, or make a new one.")
	}
	pasteLink(t, p, link)
	p.Await("the link opened at T3 Code's address in the tunnel", `location.href === `+jsString(opened), 10*time.Second)
	for _, u := range proxy.asked() {
		if strings.Contains(u, "token") || strings.Contains(u, "192.168.50.104") || strings.Contains(u, "nas.lan") {
			t.Errorf("a request carried a link: %s", u)
		}
	}
	scriptErrors(t, p)

	// A port only another relay's service has: not opened, and why.
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = slices.DeleteFunc(r.PhoneAddrs, func(a network.PhoneAddr) bool { return a.Addr.String() == t3At })
		r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.MustParseAddrPort(elsewhereAt), Device: n.desktop.dev.ID,
			Port: "Builds", Via: [][]byte{n.picardKey[:]}})
	})
	openStart(p, 5)
	pasteLink(t, p, link)
	boxSays(t, p, "Builds · 10.98.99.5:3773 can’t be opened here: only through picard.")

	// Two such: the box doesn't ask which.
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.MustParseAddrPort(laptopAt), Device: n.laptop.dev.ID,
			Port: "T3 Code", Via: [][]byte{n.picardKey[:]}})
	})
	openStart(p, 6)
	pasteLink(t, p, link)
	boxSays(t, p, "None of the services on port 3773 can be opened here:")
	if got := boxChoices(p); len(got) != 2 || got[0].Href != "" || got[1].Href != "" {
		t.Errorf("the choices, none to open: %+v", got)
	}
}

// The offline pages in a browser: their link is big enough for a finger.
// KAKEL_SHOTS keeps a picture of each, light and dark.
func TestWGOfflinePagesInABrowser(t *testing.T) {
	n := newPageNet(t)
	b, _ := browser(t, n.ph)
	for name, at := range map[string]string{"offline-page": awayAt, "not-carried-page": elsewhereAt, "too-old-page": oldAt} {
		p := b.Open(t, "http://"+at+"/", 412, 915, 2, "")
		p.Await("the page", `document.querySelector("h1") !== null`, 20*time.Second)
		touchable(t, p, "p > a")
		dark(p, false)
		pageShot(t, p, name+".png")
		dark(p, true)
		pageShot(t, p, name+"-dark.png")
		p.Close()
	}
}
