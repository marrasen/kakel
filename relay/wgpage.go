//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/kakel/network"
)

// What the phone sees (review/phones-plan.md): the relay's own pages,
// in plain HTML.
//
//   - The start page at http://10.98.99.1 (and http://start.kakel with
//     names on): which relay the phone is in through, and one row per
//     live map entry with its link, https:// where its kakel says the
//     port speaks HTTPS (startHTTPS), a dot that is green while its
//     kakel is on this relay and takes phones' streams, and the entries
//     this relay doesn't carry grey. Below them, the fix-a-link box: a
//     pairing link that names a computer's own address, as T3 Code's
//     http://192.168.50.104:3773/pair#token=…, is opened at the
//     service's address in the tunnel instead. The swap is done by the
//     page's one small script, on the phone: the link never reaches the
//     relay. A Content-Security-Policy allows that script alone, by its
//     hash, and nothing from anywhere else. Everything but the box works
//     without script.
//   - A page on the service's own port of a mapped address, when the
//     phone can't be carried there: its kakel is away, too old, has
//     Everything off, no longer offers the port, or this relay doesn't
//     carry the address. Status 503, no script. SSH, which speaks first
//     from the server, gets a reset instead, as does every port nothing
//     is mapped at.
//
// Each page answers only a browser that asked for its own address or
// name. Any other name is a page on the internet whose DNS was pointed
// at the tunnel to read what is here (DNS rebinding): it gets status 421
// and nothing about the network.

// startAt is the start page's address and port in the tunnel.
var startAt = netip.AddrPortFrom(tunnelSelf, 80)

// The words a kakel refuses a phone's knock with, that the relay has a
// page for (app/netphones.go says them).
const (
	RefusePhoneNotIn    = "that phone isn't in the network"
	RefuseNotOffered    = "this kakel doesn't offer that port now"
	RefuseEverythingOff = "Everything is off on this kakel"
	RefuseBusy          = "this kakel is busy with other phones' connections; try again in a moment"
)

// wgPagesQueue is how many accepted connections may wait for the page
// server at once. More are closed: a phone opens a handful at most.
const wgPagesQueue = 64

// wgPages serves the relay's pages on connections the stack accepted.
type wgPages struct {
	s    *NetworkServer
	srv  *http.Server
	ln   *pageListener
	once sync.Once
}

// pageKey is the context key a connection's page is kept under.
type pageKey struct{}

// pageConn is an accepted connection and the page it is answered with.
type pageConn struct {
	net.Conn
	serve http.HandlerFunc
}

// pageListener hands the page server the connections it is given.
type pageListener struct {
	conns chan *pageConn
	done  chan struct{}
	once  sync.Once
}

func (l *pageListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pageListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *pageListener) Addr() net.Addr { return &net.TCPAddr{IP: tunnelSelf.AsSlice(), Port: 80} }

func newWGPages(s *NetworkServer) *wgPages {
	p := &wgPages{s: s, ln: &pageListener{conns: make(chan *pageConn, wgPagesQueue), done: make(chan struct{})}}
	p.srv = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serve, ok := r.Context().Value(pageKey{}).(http.HandlerFunc); ok {
				serve(w, r)
			}
		}),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if pc, ok := c.(*pageConn); ok {
				return context.WithValue(ctx, pageKey{}, pc.serve)
			}
			return ctx
		},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	return p
}

// hand has the page server answer c with serve.
func (p *wgPages) hand(c net.Conn, serve http.HandlerFunc) {
	p.once.Do(func() { go func() { _ = p.srv.Serve(p.ln) }() })
	select {
	case p.ln.conns <- &pageConn{Conn: c, serve: serve}:
	case <-p.ln.done:
		_ = c.Close()
	default:
		_ = c.Close()
	}
}

// close stops the page server and closes the connections it serves.
func (p *wgPages) close() {
	_ = p.ln.Close()
	_ = p.srv.Close()
	for {
		select {
		case c := <-p.ln.conns:
			_ = c.Close()
		default:
			return
		}
	}
}

// startHosts are the hosts the start page answers.
var startHosts = hostsAt(startAt.Port(), tunnelSelf.String(), strings.TrimSuffix(startName, "."))

// hostsAt are the Host headers a browser sends for the hosts names on
// port: with the port, and without it on 80.
func hostsAt(port uint16, names ...string) []string {
	var out []string
	for _, n := range names {
		out = append(out, net.JoinHostPort(n, strconv.Itoa(int(port))))
		if port == 80 {
			out = append(out, n)
		}
	}
	return out
}

// hostsOf are the hosts the page on the map entry a's port answers: its
// address, and every name of that address in addrs, the live map. DNS
// names an address, not a port, so a name one entry has leads to the
// address's other ports too.
func hostsOf(addrs []network.PhoneAddr, a network.PhoneAddr) []string {
	names := []string{a.Addr.Addr().String()}
	for _, o := range addrs {
		if o.Name != "" && o.Addr.Addr() == a.Addr.Addr() {
			names = append(names, o.Name)
		}
	}
	return hostsAt(a.Addr.Port(), names...)
}

// hostAsked is a request's Host header as hostsAt writes it: in lower
// case, and without the dot a full DNS name may end in.
func hostAsked(h string) string {
	h = strings.ToLower(h)
	if name, port, err := net.SplitHostPort(h); err == nil {
		return net.JoinHostPort(strings.TrimSuffix(name, "."), port)
	}
	return strings.TrimSuffix(h, ".")
}

// forHosts has h answer only requests for one of hosts. Any other gets
// status 421 (Misdirected Request) and nothing about the network. The
// log says so without the host asked for, which is the asker's word.
func (w *relayWG) forHosts(from netip.Addr, to netip.AddrPort, who string, hosts []string, h http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		if slices.Contains(hosts, hostAsked(r.Host)) {
			h(rw, r)
			return
		}
		w.logOnce(from, to, "host", "network relay: WireGuard: refused %s's request to %s: it asked for another host (status 421)", who, to)
		rw.Header().Set("Cache-Control", "no-store")
		rw.Header().Set("Connection", "close")
		http.Error(rw, "That address isn't served here.", http.StatusMisdirectedRequest)
	}
}

// servePage accepts req and answers it with serve.
func (w *relayWG) servePage(req *WGRequest, serve http.HandlerFunc) {
	c, err := req.Accept()
	if err != nil {
		return
	}
	w.pages.hand(c, serve)
}

// sshLike reports whether the map entry a is SSH, which speaks first
// from the server: a page there would only confuse the client, so it
// gets a reset. It is a guess, as the roster doesn't say what a port
// offers (network.PhoneAddr.SSHGuess): a web page taken for SSH still opens
// as any other, and gets a reset in place of the page that says why it
// can't be reached.
func sshLike(a network.PhoneAddr) bool { return a.SSHGuess() }

// phoneShown is a map entry's address as the pages show it: without the
// port when it is 80.
func phoneShown(a netip.AddrPort) string {
	if a.Port() == 80 {
		return a.Addr().String()
	}
	return a.String()
}

// The pages' look. A green dot is said in words too: a dot alone is lost
// on a screen reader, and on colour-blind eyes.
const pageStyle = `
:root { color-scheme: light dark; --fg: #1d1f21; --bg: #fafafa; --muted: #5f6368; --line: #dadce0;
  --on: #188038; --off: #9aa0a6; --warn: #b06000; --link: #1a5fb4; --card: #ffffff; }
@media (prefers-color-scheme: dark) {
  :root { --fg: #e8eaed; --bg: #17181a; --muted: #a0a4a8; --line: #3c4043;
    --on: #5bb974; --off: #80868b; --warn: #fdd663; --link: #8ab4f8; --card: #202124; }
}
* { box-sizing: border-box; }
body { margin: 0; background: var(--bg); color: var(--fg);
  font: 17px/1.5 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
main { max-width: 40rem; margin: 0 auto; padding: 24px 16px 48px; }
h1 { font-size: 1.5rem; line-height: 1.25; margin: 0 0 8px; }
h2 { font-size: 1.1rem; margin: 32px 0 8px; }
p { margin: 8px 0; }
.muted { color: var(--muted); }
a { color: var(--link); }
code { font: 0.95em ui-monospace, "SF Mono", Menlo, Consolas, monospace; overflow-wrap: anywhere; }
ul.services { list-style: none; margin: 0; padding: 0; }
ul.services li { display: grid; grid-template-columns: 14px 1fr; column-gap: 12px; padding: 12px 0;
  border-bottom: 1px solid var(--line); }
ul.services li > * { grid-column: 2; }
ul.services li > .dot { grid-column: 1; grid-row: 1; width: 12px; height: 12px; margin-top: 7px;
  border-radius: 50%; background: var(--off); }
ul.services li[data-state="on"] > .dot { background: var(--on); }
ul.services li[data-state="away"] > .dot, ul.services li[data-state="old"] > .dot { background: transparent; box-shadow: inset 0 0 0 2px var(--warn); }
ul.services li[data-state="elsewhere"] { color: var(--muted); }
ul.services li[data-state="elsewhere"] > .dot { background: transparent; box-shadow: inset 0 0 0 2px var(--off); }
.name { font-weight: 600; overflow-wrap: anywhere; }
.where { overflow-wrap: anywhere; }
/* A finger needs 44 px. The padding gives it, and the margin takes it
   back from the layout, so the rows stay as close as their text. */
.where a, p > a { display: inline-block; position: relative; padding: 10px 0; margin: -10px 0; }
.state { font-size: 0.9rem; color: var(--muted); }
ul.services li[data-state="on"] .state { color: var(--on); }
form { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-top: 12px; }
label { flex-basis: 100%; font-weight: 600; }
input { flex: 1 1 14rem; min-width: 0; font: inherit; padding: 10px 12px; border-radius: 8px;
  border: 1px solid var(--line); background: var(--card); color: var(--fg); }
button { font: inherit; padding: 10px 18px; border-radius: 8px; border: 0; background: var(--link); color: var(--bg); }
#fix-out:not(:empty) { margin-top: 12px; padding: 12px; border-radius: 8px; background: var(--card);
  border: 1px solid var(--line); animation: grow 0.2s ease-out; }
#fix-out ul { margin: 8px 0 0; padding-left: 20px; }
#fix-out li { margin: 2px 0; padding: 10px 0; }
#fix-out li > a { display: block; padding: 10px 0; margin: -10px 0; }
@keyframes grow { from { opacity: 0; transform: translateY(-4px); } }
@media (prefers-reduced-motion: reduce) { #fix-out:not(:empty) { animation: none; } }
`

// fixScript is the start page's one script: the fix-a-link box. It
// reads the services from the rows, swaps the pasted link's host for the
// service's address in the tunnel, and keeps the path, query and # part
// exactly as pasted. It writes only text and links, never HTML.
//
// The link may hold a token, so it must not open at another computer's
// service. A link that names an address or a name of the map goes there
// or nowhere, and so does one that names an address of the tunnel or a
// .kakel name the map no longer has. Any other is matched by port among all the rows, also
// those this relay doesn't carry: it opens at once only when a single
// service has the port. With more, the user picks.
//
// A service that speaks HTTPS is opened by https, whatever the link says,
// and answers at 443 on its own computer: a link to port 443 means it,
// though its port in the tunnel is another.
const fixScript = `(function () {
  "use strict";
  var form = document.getElementById("fix-form");
  var input = document.getElementById("link");
  var out = document.getElementById("fix-out");
  if (!form || !input || !out) { return; }
  form.hidden = false;
  function say(text) {
    out.textContent = "";
    var p = document.createElement("p");
    p.textContent = text;
    out.appendChild(p);
    return p;
  }
  function parse(text) {
    var m = /^([a-zA-Z][a-zA-Z0-9+.\-]*):\/\/([^\/?#]*)([\s\S]*)$/.exec(text);
    var scheme;
    if (m) {
      scheme = m[1].toLowerCase();
    } else {
      m = /^()([^\/?#:\s]+(?::[0-9]*)?)([\/?#][\s\S]*)?$/.exec(text);
      if (!m) { return null; }
      scheme = "http";
    }
    if (scheme !== "http" && scheme !== "https") { return { bad: "scheme" }; }
    var auth = m[2];
    var hostPort = auth.slice(auth.lastIndexOf("@") + 1);
    var hp = /^(\[[^\]]*\]|[^:\[\]]+)(?::([0-9]*))?$/.exec(hostPort);
    if (!hp) { return null; }
    var port = hp[2] ? String(Number(hp[2])) : scheme === "https" ? "443" : "80";
    return { scheme: scheme, host: hp[1].toLowerCase(), port: port, rest: m[3] || "" };
  }
  function services() {
    var out = [];
    var rows = document.querySelectorAll("li[data-port]");
    for (var i = 0; i < rows.length; i++) {
      var d = rows[i].dataset;
      var why = "";
      if (d.web !== "1") {
        why = "it’s SSH, not a web page";
      } else if (d.carried !== "1") {
        why = rows[i].querySelector(".state").textContent;
        why = why.charAt(0).toLowerCase() + why.slice(1);
      }
      out.push({ addr: d.addr, port: d.port, name: d.name, dns: d.dns || "", https: d.https === "1", why: why });
    }
    return out;
  }
  function swapped(l, s) {
    var scheme = s.https ? "https" : l.scheme;
    var port = s.port === (scheme === "https" ? "443" : "80") ? "" : ":" + s.port;
    return scheme + "://" + s.addr + port + l.rest;
  }
  function label(s) {
    var at = s.port === "80" ? s.addr : s.addr + ":" + s.port;
    return s.name + " · " + at + (s.dns ? " (" + s.dns + ")" : "");
  }
  form.addEventListener("submit", function (e) {
    e.preventDefault();
    var text = input.value.trim();
    if (!text) { say("Paste a pairing link first."); return; }
    var l = parse(text);
    if (!l) { say("That doesn’t look like a link. Paste the whole link, starting with http://."); return; }
    if (l.bad) { say("This box opens http and https links only."); return; }
    var all = services();
    var host = l.host.replace(/\.$/, "");
    // A name is an address's, so it leads to all the address's ports.
    var at = all.filter(function (s) { return s.addr === host || (s.dns && s.dns === host); })
      .map(function (s) { return s.addr; });
    var named = all.filter(function (s) { return at.indexOf(s.addr) >= 0; });
    if (!named.length && (/^10\.98\.(96|97|98|99)\.[0-9]+$/.test(host) || /\.kakel$/.test(host))) {
      say("No service here is at " + host + " now. Check the link, or make a new one.");
      return;
    }
    var same = (named.length ? named : all).filter(function (s) {
      return s.port === l.port || (s.https && l.port === "443");
    });
    if (same.length === 0) {
      say((named.length ? "Nothing at " + host : "No service here") + " uses port " + l.port +
        ". Check the link, or add the service on a kakel, in Settings › Network › Phone addresses.");
      return;
    }
    if (same.length === 1 && same[0].why) {
      say(label(same[0]) + " can’t be opened here: " + same[0].why + ".");
      return;
    }
    if (same.length === 1) {
      say("Opening " + label(same[0]) + "…");
      window.location.assign(swapped(l, same[0]));
      return;
    }
    if (same.every(function (s) { return s.why; })) {
      say("None of the services on port " + l.port + " can be opened here:");
    } else {
      say("More than one service uses port " + l.port + ". Which one is it?");
    }
    var ul = document.createElement("ul");
    same.forEach(function (s) {
      var li = document.createElement("li");
      if (s.why) {
        li.className = "muted";
        li.textContent = label(s) + " can’t be opened here: " + s.why;
      } else {
        var a = document.createElement("a");
        a.href = swapped(l, s);
        a.textContent = label(s);
        li.appendChild(a);
      }
      ul.appendChild(li);
    });
    out.appendChild(ul);
  });
})();`

// hashOf is a CSP source for an inline script or style: its SHA-256.
func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// The pages' Content-Security-Policy: nothing from anywhere, but the
// inline style and, on the start page, its one script, each by its
// hash. No form is ever sent: the fix-a-link box keeps its link on the
// phone even should its script fail.
var (
	startPolicy = "default-src 'none'; script-src " + hashOf(fixScript) + "; style-src " + hashOf(pageStyle) +
		"; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"
	plainPolicy = "default-src 'none'; style-src " + hashOf(pageStyle) +
		"; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"
)

// startRow is one row of the start page.
type startRow struct {
	Port, Addr, PortNum, Shown, URL, DNS string
	// State is "on", "away", "old" or "elsewhere"; Words says it.
	State, Words string
	SSH, Carried bool
	// HTTPS says the port speaks HTTPS, as its kakel answered.
	HTTPS bool
}

// startData is what the start page shows.
type startData struct {
	Relay string
	Rows  []startRow
	// Names says names are on: the page says what stops them working.
	Names bool
	Style template.CSS
	// Script is the fix-a-link box's.
	Script template.JS
}

var startTemplate = template.Must(template.New("start").Funcs(pageFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>Your services · kakel</title>
<style>{{.Style}}</style>
</head>
<body>
<main>
<h1>You're in through {{text .Relay}}</h1>
<p class="muted">These are the services this phone can open. A green dot means its kakel is on this relay now.</p>
<h2 id="services">Services</h2>
{{if .Rows}}<ul class="services" aria-labelledby="services">
{{range .Rows}}<li data-state="{{.State}}" data-addr="{{.Addr}}" data-port="{{.PortNum}}" data-name="{{.Port}}"{{if .DNS}} data-dns="{{.DNS}}"{{end}} data-carried="{{if .Carried}}1{{else}}0{{end}}" data-web="{{if .SSH}}0{{else}}1{{end}}"{{if .HTTPS}} data-https="1"{{end}}>
<span class="dot" aria-hidden="true"></span>
<span class="name">{{text .Port}}</span>
<span class="where">{{if .SSH}}<code>ssh user@{{.Addr}}{{if ne .PortNum "22"}} -p {{.PortNum}}{{end}}</code>{{else if .Carried}}<a href="{{.URL}}">{{.Shown}}</a>{{else}}{{.Shown}}{{end}}{{if .DNS}} <span class="muted">· {{.DNS}}</span>{{end}}</span>
<span class="state">{{text .Words}}</span>
</li>
{{end}}</ul>
{{else}}<p>Nothing is mapped for phones yet. Add a service on a kakel, in Settings › Network › Phone addresses.</p>
{{end}}{{if .Names}}<p class="muted">Names ending in .kakel work only while the tunnel is on. If this phone has a Private DNS provider set, in Android's Settings › Network › Private DNS, the names don't work on it. The addresses always do.</p>
{{end}}
<h2 id="fix">Open a pairing link</h2>
<p>Some apps, as T3 Code, pair with a link that names their computer's own address, such as http://192.168.1.20:3773/pair. Paste it here, and this page opens it at that service's address in the tunnel instead. The swap is made on this phone, and the part after # isn't sent when the link opens.</p>
<noscript><p>This box needs JavaScript, which is off in this browser. The rest of the page works without it.</p></noscript>
<form id="fix-form" novalidate hidden>
<label for="link">Pairing link</label>
<input id="link" type="url" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="http://192.168.1.20:3773/pair#token=…">
<button type="submit">Open</button>
</form>
<div id="fix-out" role="status" aria-live="polite"></div>
</main>
<script>{{.Script}}</script>
</body>
</html>
`))

// pageFuncs are the pages' template functions. text escapes s for the
// text of an element, leaving apostrophes as they are, so the words read
// as written in the page's source too ("isn't", not "isn&#39;t"). It is
// for element text only, never an attribute.
var pageFuncs = template.FuncMap{
	"text": func(s string) template.HTML {
		return template.HTML(strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;").Replace(s))
	},
}

// plainData is what a page on a service's port shows.
type plainData struct {
	Title, Why, More, Seen string
	Style                  template.CSS
}

var plainTemplate = template.Must(template.New("plain").Funcs(pageFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>{{text .Title}} · kakel</title>
<style>{{.Style}}</style>
</head>
<body>
<main>
<h1>{{text .Title}}</h1>
<p>{{text .Why}}</p>
{{if .Seen}}<p>{{text .Seen}}</p>{{end}}
{{if .More}}<p>{{text .More}}</p>{{end}}
<p class="muted">Reload this page to try again.</p>
<p><a href="http://10.98.99.1/">All your services</a></p>
</main>
</body>
</html>
`))

// ownRelayLocked is this relay's entry in the roster r, found by its
// certificate's pin, with s.mu held.
func (s *NetworkServer) ownRelayLocked(r *network.Roster) (network.Relay, bool) {
	if r == nil {
		return network.Relay{}, false
	}
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return string(rl.Pin) == string(s.cur.pin) })
	if i < 0 {
		return network.Relay{}, false
	}
	return r.Relays[i], true
}

// relayAt is where the relay rl is in r, by its certificate's pin and
// address, or -1.
func relayAt(r *network.Roster, rl network.Relay) int {
	return slices.IndexFunc(r.Relays, func(x network.Relay) bool {
		return x.Address == rl.Address && string(x.Pin) == string(rl.Pin)
	})
}

// relayNameIn is what the relay rl of r is called (Roster.RelayNames).
func relayNameIn(r *network.Roster, rl network.Relay) string {
	if i := relayAt(r, rl); i >= 0 {
		return r.RelayNames()[i]
	}
	return network.RelayName(rl)
}

// startPageLocked is the start page as the newest roster and the
// control sockets say it now, with s.mu held. own is this relay's
// WireGuard key, and https the ports that speak HTTPS (startHTTPS).
func (s *NetworkServer) startPageLocked(own [32]byte, https map[wgHTTPSKey]bool) startData {
	d := startData{Style: template.CSS(pageStyle), Script: template.JS(fixScript)}
	r := s.rosters.newest()
	me, ok := s.ownRelayLocked(r)
	d.Relay = "this relay"
	if ok {
		d.Relay = relayNameIn(r, me)
	}
	if r == nil {
		return d
	}
	d.Names = r.PhoneNames
	for _, a := range r.LivePhoneAddrs() {
		row := startRow{Port: a.Port, Addr: a.Addr.Addr().String(), PortNum: strconv.Itoa(int(a.Addr.Port())),
			Shown: phoneShown(a.Addr), SSH: sshLike(a), Carried: a.Carries(own[:])}
		row.HTTPS = https[wgHTTPSKey{a.Device, phoneAsked(a)}]
		row.URL = "http://" + row.Shown + "/"
		if row.HTTPS {
			row.URL = "https://" + a.Addr.String() + "/"
		}
		if r.PhoneNames {
			row.DNS = a.Name
		}
		ctl := s.controls[a.Device]
		switch {
		case !row.Carried:
			row.State = "elsewhere"
			row.Words = "No relay carries it now"
			if by := carriersOf(r, a, own); by != "" {
				row.Words = "Only through " + by
			}
		case ctl == nil:
			row.State, row.Words = "away", "Its kakel isn't on this relay now"
		case !ctl.phones:
			row.State, row.Words = "old", "Its kakel is too old for phones"
		default:
			row.State, row.Words = "on", "Ready"
		}
		d.Rows = append(d.Rows, row)
	}
	return d
}

// carriersOf names the relays other than this one that carry a, as
// "home" or "home or picard", or "" when none does.
func carriersOf(r *network.Roster, a network.PhoneAddr, own [32]byte) string {
	var names []string
	for _, rl := range r.WireGuardRelays() {
		if string(rl.WireGuard.Key) != string(own[:]) && a.Carries(rl.WireGuard.Key) {
			names = append(names, relayNameIn(r, rl))
		}
	}
	return strings.Join(names, " or ")
}

// tunnelsOf names the tunnels of the relays other than this one that
// carry a, as "home", or "" when none does.
func tunnelsOf(r *network.Roster, a network.PhoneAddr, own [32]byte) string {
	var names []string
	for _, rl := range r.WireGuardRelays() {
		if string(rl.WireGuard.Key) != string(own[:]) && a.Carries(rl.WireGuard.Key) {
			if i := relayAt(r, rl); i >= 0 {
				names = append(names, r.TunnelNames()[i])
			}
		}
	}
	return strings.Join(names, " or ")
}

// wgAskLimit is how long the start page waits for the kakels to say which
// of their ports speak HTTPS. One that doesn't in time has http links.
const wgAskLimit = 2 * time.Second

// wgHTTPSKey is an address in the tunnel, and the kakel that says it
// speaks HTTPS: its word holds only while the map has it there.
type wgHTTPSKey struct{ device, addr string }

// phoneAsked is the map entry a's address as a kakel is asked about it.
func phoneAsked(a network.PhoneAddr) string {
	return netip.AddrPortFrom(a.Addr.Addr().Unmap().WithZone(""), a.Addr.Port()).String()
}

// startHTTPS asks the kakels on this relay, all at once, which of the
// ports they have on the start page speak HTTPS, for the phone phone at
// from, which the log calls who. The roster doesn't say: a port a kakel
// offers at 443 has another port in the tunnel, where 443 is kept. Each
// kakel is asked about its own addresses only. One too old to be asked
// says nothing, and so does one that can't be reached: its links are
// http, where this relay's page says why.
func (s *NetworkServer) startHTTPS(ctx context.Context, w *relayWG, from netip.Addr, phone, who string) map[wgHTTPSKey]bool {
	asking := map[*control][]string{}
	ids := map[*control]string{}
	s.mu.Lock()
	if r := s.rosters.newest(); r != nil {
		for _, a := range r.LivePhoneAddrs() {
			if ctl := s.controls[a.Device]; ctl != nil && ctl.asks && a.Carries(w.pub[:]) && !sshLike(a) {
				asking[ctl], ids[ctl] = append(asking[ctl], phoneAsked(a)), a.Device
			}
		}
	}
	s.mu.Unlock()
	ask, cancel := context.WithTimeout(ctx, wgAskLimit)
	defer cancel()
	var mu sync.Mutex
	out := map[wgHTTPSKey]bool{}
	var all sync.WaitGroup
	for ctl, addrs := range asking {
		all.Go(func() {
			https, err := s.splice.askHTTPS(ask, ctl.h, phone, addrs)
			if err != nil {
				if ctx.Err() != nil {
					// The phone left: nobody sees the page.
					return
				}
				w.logOnce(from, startAt, "https "+ids[ctl], "network relay: WireGuard: the start page for %s links %s's ports with http: asked which speak HTTPS: %v (more like it are left out for a minute)",
					who, network.IDPrefix(ids[ctl])+"…", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, a := range https {
				out[wgHTTPSKey{ids[ctl], a}] = true
			}
		})
	}
	all.Wait()
	return out
}

// serveStart answers the start page to the phone phone at from, which the
// log calls who.
func (s *NetworkServer) serveStart(wg *relayWG, from netip.Addr, phone, who string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "The start page is only read.", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path != "/" {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		https := s.startHTTPS(r.Context(), wg, from, phone, who)
		s.mu.Lock()
		d := s.startPageLocked(wg.pub, https)
		s.mu.Unlock()
		var b bytes.Buffer
		if err := startTemplate.Execute(&b, d); err != nil {
			s.logf("network relay: WireGuard: the start page: %v", err)
			http.Error(w, "The start page could not be made.", http.StatusInternalServerError)
			return
		}
		pageHeaders(w, startPolicy)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b.Bytes())
	}
}

// pageHeaders sets what every page of the relay says.
func pageHeaders(w http.ResponseWriter, policy string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

// whyPage is the page for a phone that can't be carried to a, and why
// (one of the wg… reasons, or the kakel's refusal), as worked out now.
// seen is when a's kakel was last on this relay, zero when unknown.
func whyPage(r *network.Roster, a network.PhoneAddr, own [32]byte, relayName, why, refused string, seen time.Time, now time.Time) plainData {
	d := plainData{Title: a.Port + " can't be reached", Style: template.CSS(pageStyle)}
	at := a.Port + " at " + phoneShown(a.Addr) + " can't be reached: "
	switch why {
	case wgNotCarried:
		d.Why = at + "this relay, " + relayName + ", doesn't carry it."
		if t := tunnelsOf(r, a, own); t != "" {
			d.More = "In the WireGuard app, turn on " + t + "."
		} else {
			d.More = "No relay that runs WireGuard carries it. Tick a relay for it on a kakel, in Settings › Network › Phone addresses."
		}
	case wgAway:
		d.Why = at + "its kakel isn't on this relay now."
		if seen.IsZero() {
			d.Seen = "It hasn't been on this relay since the relay started."
		} else {
			d.Seen = "Last seen " + ago(now.Sub(seen)) + "."
		}
		d.More = "Check that the computer is on and kakel is running there."
	case wgTooOld:
		d.Why = at + "its kakel is too old for phones."
		d.More = "Update kakel on that computer."
	case wgRefused:
		switch refused {
		case RefuseEverythingOff:
			d.Why = at + "its kakel has Everything off."
			d.More = "Turn Everything on in that kakel, in Settings › Network."
		case RefuseNotOffered:
			d.Why = at + "its kakel no longer offers " + a.Port + "."
			d.More = "Offer it again on that kakel, in Settings › Network › Ports this kakel offers."
		case RefusePhoneNotIn:
			d.Why = at + "its kakel doesn't know this phone."
			d.More = "Its kakel may not have the newest list of phones yet: try again in a moment. If this phone was removed from the network, add it again."
		case RefuseBusy:
			d.Why = at + "its kakel is busy with other phones' connections."
			d.More = "Try again in a moment."
		case "":
			d.Why = at + "its kakel said no."
		default:
			d.Why = at + "its kakel said no: " + refused + "."
		}
	case wgBusy:
		d.Why = at + "its kakel is busy with other phones' connections."
		d.More = "Try again in a moment."
	default:
		d.Why = at + "its kakel didn't answer."
		d.More = "Try again in a moment."
	}
	return d
}

// More reasons a phone isn't carried, after the knock.
const (
	wgRefused  = "its kakel refused"
	wgBusy     = "busy"
	wgNoAnswer = "no answer"
)

// ago says a span in plain words, as "12 minutes ago".
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute ago"
	case d < 2*time.Minute:
		return "a minute ago"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d/time.Minute))
	case d < 2*time.Hour:
		return "an hour ago"
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%d days ago", int(d/(24*time.Hour)))
}

// servePlain answers d with status 503 to every request, and closes the
// connection after: the next one is decided afresh.
func (s *NetworkServer) servePlain(d plainData) http.HandlerFunc {
	var b bytes.Buffer
	if err := plainTemplate.Execute(&b, d); err != nil {
		s.logf("network relay: WireGuard: a page for a phone: %v", err)
	}
	page := b.Bytes()
	return func(w http.ResponseWriter, r *http.Request) {
		pageHeaders(w, plainPolicy)
		w.Header().Set("Connection", "close")
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.Method != http.MethodHead {
			_, _ = w.Write(page)
		}
	}
}
