// Command kakel-wgspike is a throwaway test server for issue #405. Never
// merge it. It runs WireGuard on a UDP port with a userspace network
// stack (gVisor), so a phone with the WireGuard app can reach:
//
//   - http://10.98.99.1/ — a page with the phone's address, a live clock
//     and a count of DNS queries seen
//   - http://10.98.99.1/5mb — 5 MB of bytes
//   - DNS at 10.98.99.1:53 — spike.kakel is 10.98.99.1, the rest goes to
//     the system resolver
//   - each -forward address — plain TCP passed on to a LAN target
//
// With -check <config> it is a WireGuard client instead, and runs the same
// checks a phone would through the tunnel.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"rsc.io/qr"
)

var (
	serverAddr = netip.MustParseAddr("10.98.99.1")
	phoneAddr  = netip.MustParseAddr("10.98.98.2")
)

const (
	mtu      = 1280
	fiveMB   = 5 << 20
	spikeDNS = "spike.kakel."
)

type forward struct {
	listen netip.AddrPort
	target string
}

type forwards []forward

func (f *forwards) String() string { return fmt.Sprint(*f) }

func (f *forwards) Set(s string) error {
	l, t, ok := strings.Cut(s, "=")
	if !ok {
		return errors.New("want 10.98.99.2:80=host:port")
	}
	ap, err := netip.ParseAddrPort(l)
	if err != nil {
		return err
	}
	if !netip.MustParsePrefix("10.98.99.0/24").Contains(ap.Addr()) || ap.Addr() == serverAddr {
		return fmt.Errorf("%s: forward addresses are 10.98.99.2 to 10.98.99.254", ap.Addr())
	}
	if _, _, err := net.SplitHostPort(t); err != nil {
		return err
	}
	*f = append(*f, forward{ap, t})
	return nil
}

type config struct {
	port     int
	dir      string
	endpoint string
	upstream string
	forwards forwards
	verbose  bool
}

func main() {
	var c config
	flag.IntVar(&c.port, "port", 51820, "UDP port WireGuard listens on")
	flag.StringVar(&c.dir, "dir", "wgspike", "folder for the keys, client.conf and client.png")
	flag.StringVar(&c.endpoint, "endpoint", "", "host:port the phone dials, written into the client config (default: this machine's address and -port)")
	flag.StringVar(&c.upstream, "upstream", "", "DNS server for names other than spike.kakel (default: first nameserver in /etc/resolv.conf, else 1.1.1.1:53)")
	flag.Var(&c.forwards, "forward", "10.98.99.N:port=host:port, pass TCP on to a LAN target (repeatable)")
	flag.BoolVar(&c.verbose, "v", false, "log WireGuard's own messages")
	check := flag.String("check", "", "act as a client: read this WireGuard config and run the checks through the tunnel")
	forwardCheck := flag.String("check-forward", "", "with -check: also GET http://<this>/ through the tunnel, e.g. 10.98.99.2:80")
	flag.Parse()

	if *check != "" {
		if err := runCheck(*check, *forwardCheck, log.Printf); err != nil {
			log.Fatal(err)
		}
		return
	}

	s, err := start(c)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(s.conf)
	printQR(os.Stdout, s.conf)
	log.Printf("client config and QR written to %s and %s", filepath.Join(c.dir, "client.conf"), filepath.Join(c.dir, "client.png"))
	log.Printf("WireGuard on UDP %d; page http://%s/", c.port, serverAddr)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	s.close()
}

type server struct {
	conf    string
	dev     *device.Device
	queries atomic.Int64
	closers []io.Closer
}

func (s *server) close() {
	for _, c := range s.closers {
		c.Close()
	}
	s.dev.Close()
}

// start brings the server up and returns once it is listening.
func start(c config) (*server, error) {
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return nil, err
	}
	serverKey, err := loadKey(filepath.Join(c.dir, "server.key"))
	if err != nil {
		return nil, err
	}
	phoneKey, err := loadKey(filepath.Join(c.dir, "phone.key"))
	if err != nil {
		return nil, err
	}
	endpoint := c.endpoint
	if endpoint == "" {
		endpoint = net.JoinHostPort(outboundIP(), strconv.Itoa(c.port))
	}
	upstream := c.upstream
	if upstream == "" {
		upstream = systemResolver()
	}

	s := &server{}
	s.conf = fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s/32
DNS = %s
MTU = %d

[Peer]
PublicKey = %s
Endpoint = %s
AllowedIPs = 10.98.99.0/24
PersistentKeepalive = 25
`, b64(phoneKey), phoneAddr, serverAddr, mtu, b64(publicKey(serverKey)), endpoint)
	if err := os.WriteFile(filepath.Join(c.dir, "client.conf"), []byte(s.conf), 0o600); err != nil {
		return nil, err
	}
	code, err := qr.Encode(s.conf, qr.L)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(c.dir, "client.png"), code.PNG(), 0o600); err != nil {
		return nil, err
	}

	addrs := []netip.Addr{serverAddr}
	for _, f := range c.forwards {
		addrs = append(addrs, f.listen.Addr())
	}
	tun, tnet, err := netstack.CreateNetTUN(addrs, nil, mtu)
	if err != nil {
		return nil, err
	}
	level := device.LogLevelError
	if c.verbose {
		level = device.LogLevelVerbose
	}
	s.dev = device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(level, "wg: "))
	uapi := fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=%s/32\n",
		hex.EncodeToString(serverKey), c.port, hex.EncodeToString(publicKey(phoneKey)), phoneAddr)
	if err := s.dev.IpcSet(uapi); err != nil {
		s.dev.Close()
		return nil, err
	}
	if err := s.dev.Up(); err != nil {
		s.dev.Close()
		return nil, err
	}

	web, err := tnet.ListenTCPAddrPort(netip.AddrPortFrom(serverAddr, 80))
	if err != nil {
		s.close()
		return nil, err
	}
	s.closers = append(s.closers, web)
	go http.Serve(web, s.handler())

	dns, err := tnet.ListenUDPAddrPort(netip.AddrPortFrom(serverAddr, 53))
	if err != nil {
		s.close()
		return nil, err
	}
	s.closers = append(s.closers, dns)
	go s.serveDNS(dns, upstream)

	for _, f := range c.forwards {
		l, err := tnet.ListenTCPAddrPort(f.listen)
		if err != nil {
			s.close()
			return nil, err
		}
		s.closers = append(s.closers, l)
		go serveForward(l, f.target)
		log.Printf("forwarding %s to %s", f.listen, f.target)
	}
	log.Printf("DNS: spike.kakel is %s, the rest goes to %s", serverAddr, upstream)
	return s, nil
}

// fiveMBData is the same 5 MB on every run, so a client can check its hash.
var fiveMBData = func() []byte {
	b := make([]byte, fiveMB)
	r := mrand.NewChaCha8([32]byte{'k', 'a', 'k', 'e', 'l'})
	r.Read(b)
	return b
}()

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, page, host, time.Now().Format("15:04:05"), s.queries.Load())
	})
	mux.HandleFunc("/now", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]any{
			"time":    time.Now().Format("15:04:05"),
			"queries": s.queries.Load(),
		})
	})
	mux.HandleFunc("/5mb", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(fiveMB))
		w.Header().Set("Content-Disposition", `attachment; filename="5mb.bin"`)
		w.Write(fiveMBData)
	})
	return mux
}

const page = `<!doctype html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>kakel spike</title>
<style>body{font:18px system-ui,sans-serif;margin:24px;line-height:1.5}b{font-variant-numeric:tabular-nums}.stale{color:#c00}</style>
</head><body>
<h1>kakel WireGuard spike</h1>
<p>Your address: <b>%s</b></p>
<p>Server clock: <b id="clock">%s</b> <span id="age"></span></p>
<p>DNS queries seen: <b id="queries">%d</b></p>
<p><a href="/5mb">Fetch 5 MB</a> · <a href="http://spike.kakel/">spike.kakel</a></p>
<script>
let last = Date.now();
async function tick() {
  try {
    const r = await fetch('/now', {cache: 'no-store'});
    const j = await r.json();
    document.getElementById('clock').textContent = j.time;
    document.getElementById('queries').textContent = j.queries;
    last = Date.now();
  } catch (e) {}
  const age = Math.round((Date.now() - last) / 1000);
  const el = document.getElementById('age');
  el.textContent = age > 2 ? '(no answer for ' + age + ' s)' : '';
  el.className = age > 2 ? 'stale' : '';
}
setInterval(tick, 1000);
</script>
</body></html>`

func (s *server) serveDNS(pc net.PacketConn, upstream string) {
	buf := make([]byte, 1500)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		s.queries.Add(1)
		q := append([]byte(nil), buf[:n]...)
		go func() {
			if reply := answerDNS(q, upstream); reply != nil {
				pc.WriteTo(reply, from)
			}
		}()
	}
}

// answerDNS answers spike.kakel itself and passes the rest to upstream.
func answerDNS(q []byte, upstream string) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(q)
	if err != nil {
		return nil
	}
	question, err := p.Question()
	if err != nil {
		return nil
	}
	if strings.EqualFold(question.Name.String(), spikeDNS) {
		b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, Authoritative: true, RecursionDesired: h.RecursionDesired, RecursionAvailable: true})
		b.EnableCompression()
		b.StartQuestions()
		b.Question(question)
		b.StartAnswers()
		if question.Type == dnsmessage.TypeA {
			b.AResource(dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: 60}, dnsmessage.AResource{A: serverAddr.As4()})
		}
		out, err := b.Finish()
		if err != nil {
			return nil
		}
		return out
	}
	c, err := net.DialTimeout("udp", upstream, 3*time.Second)
	if err != nil {
		return nil
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write(q); err != nil {
		return nil
	}
	reply := make([]byte, 1500)
	n, err := c.Read(reply)
	if err != nil {
		return nil
	}
	return reply[:n]
}

func serveForward(l net.Listener, target string) {
	for {
		in, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer in.Close()
			out, err := net.DialTimeout("tcp", target, 5*time.Second)
			if err != nil {
				log.Printf("forward to %s: %v", target, err)
				return
			}
			defer out.Close()
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				io.Copy(out, in)
				if tc, ok := out.(*net.TCPConn); ok {
					tc.CloseWrite()
				}
			}()
			io.Copy(in, out)
			wg.Wait()
		}()
	}
}

// loadKey reads a base64 WireGuard private key, or makes and saves one.
func loadKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(k) != 32 {
			return nil, fmt.Errorf("%s: not a WireGuard key", path)
		}
		return k, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	k[0] &= 248
	k[31] = (k[31] & 127) | 64
	return k, os.WriteFile(path, []byte(b64(k)+"\n"), 0o600)
}

func publicKey(priv []byte) []byte {
	pub, err := curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil {
		panic(err)
	}
	return pub
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// outboundIP guesses the address other machines reach this one on.
func outboundIP() string {
	c, err := net.Dial("udp", "1.1.1.1:53")
	if err != nil {
		return "127.0.0.1"
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

func systemResolver() string {
	f, err := os.Open("/etc/resolv.conf")
	if err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) >= 2 && fields[0] == "nameserver" {
				return net.JoinHostPort(fields[1], "53")
			}
		}
	}
	return "1.1.1.1:53"
}

// printQR draws the code with half blocks, two rows to a line, dark on light.
func printQR(w io.Writer, text string) {
	code, err := qr.Encode(text, qr.L)
	if err != nil {
		fmt.Fprintln(w, err)
		return
	}
	const quiet = 2
	black := func(x, y int) bool { return code.Black(x, y) }
	var sb strings.Builder
	for y := -quiet; y < code.Size+quiet; y += 2 {
		for x := -quiet; x < code.Size+quiet; x++ {
			top, bot := black(x, y), black(x, y+1)
			switch {
			case top && bot:
				sb.WriteString(" ")
			case top:
				sb.WriteString("▄")
			case bot:
				sb.WriteString("▀")
			default:
				sb.WriteString("█")
			}
		}
		sb.WriteString("\n")
	}
	fmt.Fprint(w, sb.String())
}

// clientConf is what -check needs from a WireGuard config.
type clientConf struct {
	priv, peer []byte
	addr       netip.Addr
	dns        netip.Addr
	mtu        int
	endpoint   string
}

func parseConf(text string) (clientConf, error) {
	var c clientConf
	c.mtu = 1420
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		var err error
		switch k {
		case "PrivateKey":
			c.priv, err = base64.StdEncoding.DecodeString(v)
		case "PublicKey":
			c.peer, err = base64.StdEncoding.DecodeString(v)
		case "Address":
			var p netip.Prefix
			p, err = netip.ParsePrefix(v)
			c.addr = p.Addr()
		case "DNS":
			c.dns, err = netip.ParseAddr(v)
		case "MTU":
			c.mtu, err = strconv.Atoi(v)
		case "Endpoint":
			c.endpoint = v
		}
		if err != nil {
			return c, fmt.Errorf("%s: %v", k, err)
		}
	}
	if len(c.priv) != 32 || len(c.peer) != 32 || !c.addr.IsValid() || c.endpoint == "" {
		return c, errors.New("config lacks a key, an address or an endpoint")
	}
	return c, nil
}

// runCheck brings up a WireGuard client from a config and checks, through
// the tunnel, the page, /5mb, spike.kakel, an outside name and a forward.
func runCheck(path, forwardTo string, logf func(string, ...any)) error {
	text, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	c, err := parseConf(string(text))
	if err != nil {
		return err
	}
	ep, err := net.ResolveUDPAddr("udp", c.endpoint)
	if err != nil {
		return err
	}
	tun, tnet, err := netstack.CreateNetTUN([]netip.Addr{c.addr}, []netip.Addr{c.dns}, c.mtu)
	if err != nil {
		return err
	}
	dev := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, "wg client: "))
	defer dev.Close()
	uapi := fmt.Sprintf("private_key=%s\npublic_key=%s\nendpoint=%s\nallowed_ip=10.98.99.0/24\npersistent_keepalive_interval=25\n",
		hex.EncodeToString(c.priv), hex.EncodeToString(c.peer), ep.String())
	if err := dev.IpcSet(uapi); err != nil {
		return err
	}
	if err := dev.Up(); err != nil {
		return err
	}
	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{DialContext: tnet.DialContext, DisableKeepAlives: true},
	}
	get := func(url string) ([]byte, time.Duration, error) {
		t := time.Now()
		r, err := client.Get(url)
		if err != nil {
			return nil, 0, err
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		if err == nil && r.StatusCode != 200 {
			err = fmt.Errorf("%s: %s", url, r.Status)
		}
		return b, time.Since(t), err
	}

	b, d, err := get("http://10.98.99.1/")
	if err != nil {
		return fmt.Errorf("page: %w", err)
	}
	if !strings.Contains(string(b), c.addr.String()) {
		return fmt.Errorf("page does not show our address %s", c.addr)
	}
	logf("page: ok in %v, shows %s", d.Round(time.Millisecond), c.addr)

	b, d, err = get("http://10.98.99.1/5mb")
	if err != nil {
		return fmt.Errorf("5mb: %w", err)
	}
	if len(b) != fiveMB || sha256.Sum256(b) != sha256.Sum256(fiveMBData) {
		return fmt.Errorf("5mb: got %d bytes, or the wrong ones", len(b))
	}
	logf("5mb: ok in %v (%.1f MB/s)", d.Round(time.Millisecond), float64(fiveMB)/d.Seconds()/1e6)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ips, err := tnet.LookupContextHost(ctx, "spike.kakel")
	if err != nil {
		return fmt.Errorf("spike.kakel: %w", err)
	}
	if len(ips) != 1 || ips[0] != serverAddr.String() {
		return fmt.Errorf("spike.kakel is %v, want %s", ips, serverAddr)
	}
	logf("spike.kakel: %v through the tunnel DNS", ips)

	if _, _, err = get("http://spike.kakel/"); err != nil {
		return fmt.Errorf("page by name: %w", err)
	}
	logf("http://spike.kakel/: ok")

	ips, err = tnet.LookupContextHost(ctx, "example.com")
	if err != nil {
		logf("example.com: not answered (%v); needs the internet from the server", err)
	} else {
		logf("example.com: %v, forwarded upstream", ips)
	}

	j, _, err := get("http://10.98.99.1/now")
	if err != nil {
		return fmt.Errorf("now: %w", err)
	}
	logf("now: %s", strings.TrimSpace(string(j)))

	if forwardTo != "" {
		b, d, err = get("http://" + forwardTo + "/")
		if err != nil {
			return fmt.Errorf("forward %s: %w", forwardTo, err)
		}
		logf("forward %s: ok in %v, %d bytes: %.60q", forwardTo, d.Round(time.Millisecond), len(b), b)
	}
	return nil
}
