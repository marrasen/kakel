//go:build !js

package relay

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/network"
)

// carryNet is a test network whose relay carries phones' connections to
// the kakels, as it does for real: no test serves them in its place.
type carryNet struct {
	*wgNet
	pixel testPhone
	// t3 stands in for T3 Code on the desktop: a page, and a WebSocket
	// at /ws that echoes. ssh is an echo at another port of the same
	// address in the tunnel.
	t3, ssh string
}

// The tunnel addresses of the map, both on one address: several ports
// share one.
const (
	t3At  = "10.98.99.2:3773"
	sshAt = "10.98.99.2:22"
)

// newCarryNet is a network whose relay runs WireGuard with pixel as a
// phone and the desktop's T3 Code at 10.98.99.2:3773 and an echo at
// 10.98.99.2:22, both carried by this relay.
func newCarryNet(t *testing.T) *carryNet {
	t.Helper()
	n := &carryNet{wgNet: newWGNet(t)}
	s, _ := n.running()
	s.wgServe = nil
	n.t3, n.ssh = t3Server(t), echoServer(t)
	n.pixel = newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{n.pixel.entry()}
		r.PhoneAddrs = []network.PhoneAddr{
			{Addr: netip.MustParseAddrPort(t3At), Device: n.desktop.dev.ID, Port: "T3 Code", Via: [][]byte{n.key[:]}},
			{Addr: netip.MustParseAddrPort(sshAt), Device: n.desktop.dev.ID, Port: "SSH", Via: [][]byte{n.key[:]}},
		}
	})
	return n
}

// t3Server stands in for T3 Code: "T3 Code here" at /, and a WebSocket
// that echoes at /ws.
func t3Server(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "T3 Code here") })
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		for {
			typ, b, err := c.Read(context.Background())
			if err != nil {
				return
			}
			if err := c.Write(context.Background(), typ, b); err != nil {
				return
			}
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// echoServer echoes each connection, on 127.0.0.1.
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	return ln.Addr().String()
}

// fakeKakel is a kakel's control socket on the relay, as the app keeps
// it, with what it was knocked for.
type fakeKakel struct {
	mu     sync.Mutex
	knocks []NetEvent
	// asked are the addresses it was asked about last, and asks how often
	// it was. It answers that each is offered at its port in the tunnel,
	// or at the one offers gives it, 0 to say nothing of it. silent has it
	// not answer, and hold, when not nil, not before it is closed.
	asked  []string
	asks   int
	offers map[string]uint16
	silent bool
	hold   chan struct{}
	// answer decides each phone's knock; nil brings the stream to the
	// port the address is mapped to.
	answer func(c *NetworkClient, ticket, phone, addr string)
	// stop closes its control socket for good.
	stop context.CancelFunc
}

func (k *fakeKakel) phoneKnocks() []NetEvent {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.knocks)
}

// timesAsked is how often the relay asked k at which ports it offers.
func (k *fakeKakel) timesAsked() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.asks
}

// kakel opens m's control socket on the relay, saying phones=1 when
// phones, through the relay's address or at, when given (a delayed
// link). It brings each phone's stream to the port mapped at the
// address knocked for: T3 Code or the echo.
func (n *carryNet) kakel(m netMember, phones bool, at string) *fakeKakel {
	n.t.Helper()
	return n.kakelSaying(m, phones, at, "")
}

// kakelSaying is kakel, with also after phones=1 as its control socket
// opens, as "&page=1".
func (n *carryNet) kakelSaying(m netMember, phones bool, at, also string) *fakeKakel {
	n.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	n.t.Cleanup(cancel)
	k := &fakeKakel{stop: cancel}
	opened := make(chan struct{}, 1)
	stay := &NetStay{
		Client: func() (*NetworkClient, error) {
			srv, addr := n.running()
			if at != "" {
				addr = at
			}
			return &NetworkClient{Addr: addr, Pin: srv.Pin(), Key: m.key, Phones: phones, alsoSays: also}, nil
		},
		Opened: func(*NetworkClient) {
			select {
			case opened <- struct{}{}:
			default:
			}
		},
		Phone: func(c *NetworkClient, ticket, phone, addr string, _ <-chan struct{}) {
			k.mu.Lock()
			k.knocks = append(k.knocks, NetEvent{Knock: ticket, Phone: phone, Addr: addr})
			answer := k.answer
			k.mu.Unlock()
			if answer != nil {
				go answer(c, ticket, phone, addr)
				return
			}
			go n.bring(ctx, c, ticket, addr)
		},
		Asked: func(c *NetworkClient, ticket, phone string, addrs []string, _ <-chan struct{}) {
			k.mu.Lock()
			k.asked = slices.Clone(addrs)
			k.asks++
			ports := map[string]uint16{}
			for _, a := range addrs {
				ports[a] = netip.MustParseAddrPort(a).Port()
			}
			maps.Copy(ports, k.offers)
			silent, hold := k.silent, k.hold
			k.mu.Unlock()
			if silent {
				return
			}
			go func() {
				if hold != nil {
					<-hold
				}
				_ = c.AnswerPorts(ctx, ticket, ports)
			}()
		},
		Waits: []time.Duration{50 * time.Millisecond},
	}
	go stay.Run(ctx)
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		n.t.Fatal("the kakel's control socket didn't open")
	}
	// Presence comes before any knock the test makes: wait until the
	// relay lists it.
	waitFor(n.t, func() bool {
		s, _ := n.running()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.controls[m.dev.ID] != nil
	})
	return k
}

// bring brings the stream for a phone's knock, to the server mapped at
// addr.
func (n *carryNet) bring(ctx context.Context, c *NetworkClient, ticket, addr string) {
	to := n.t3
	if addr == sshAt {
		to = n.ssh
	}
	port, err := net.Dial("tcp", to)
	if err != nil {
		_ = c.Refuse(ctx, ticket, err.Error())
		return
	}
	stream, err := c.Accept(ctx, ticket, "phone")
	if err != nil {
		_ = port.Close()
		return
	}
	go func() { _, _ = io.Copy(port, stream); _ = port.Close(); _ = stream.Close() }()
	_, _ = io.Copy(stream, port)
	_ = port.Close()
	_ = stream.Close()
}

// phoneGet fetches url through the phone, on a new connection, and is the
// body.
func phoneGet(t *testing.T, ph *wgphone.Phone, url string) string {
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
	return string(b)
}

// resetSoon dials addr through the phone and wants a refusal within a
// second.
func resetSoon(t *testing.T, ph *wgphone.Phone, addr string) {
	t.Helper()
	start := time.Now()
	c, err := ph.Dial("tcp", addr, 5*time.Second)
	if err == nil {
		_ = c.Close()
		t.Fatalf("%s took the connection", addr)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("%s: %v after %v, not a reset within a second", addr, err, took)
	}
}

// A phone's connection to a mapped address is carried to the kakel the
// map names, as one knock naming the phone and the address; two ports
// of one address go to two ports of the kakel.
func TestWGPhoneCarriedToTheKakel(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := phoneGet(t, ph, "http://"+t3At+"/"); got != "T3 Code here" {
		t.Fatalf("T3 Code said %q", got)
	}
	c, err := ph.Dial("tcp", sshAt, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	stillEchoes(t, c)
	knocks := desk.phoneKnocks()
	if len(knocks) != 2 {
		t.Fatalf("knocks %+v", knocks)
	}
	for i, want := range []string{t3At, sshAt} {
		if knocks[i].Phone != n.pixel.id || knocks[i].Addr != want {
			t.Errorf("knock %d: %+v, not pixel at %s", i, knocks[i], want)
		}
	}
	n.logs.await(t, time.Second, "phone "+network.IDPrefix(n.pixel.id), t3At, "carried to T3 Code")
}

// The relay refuses itself what it may not carry, without knocking: an
// address nothing is mapped at, a port not mapped on a mapped address,
// 443, an address whose entry doesn't name this relay, a kakel not on
// the relay, and a kakel whose control socket didn't say phones=1, which
// is never knocked. What nothing is mapped at, and SSH, get a reset
// within a second; a mapped entry's own port gets the page saying why
// (#412). Each is a line in the log saying why.
func TestWGPhoneRefusedByTheRelay(t *testing.T) {
	n := newCarryNet(t)
	_, other := wgKey(t)
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = append(r.PhoneAddrs,
			network.PhoneAddr{Addr: netip.MustParseAddrPort("10.98.99.3:80"), Device: n.desktop.dev.ID, Port: "Other", Via: [][]byte{other[:]}},
			network.PhoneAddr{Addr: netip.MustParseAddrPort("10.98.99.4:80"), Device: n.server.dev.ID, Port: "Away", Via: [][]byte{n.key[:]}},
			network.PhoneAddr{Addr: netip.MustParseAddrPort("10.98.99.5:80"), Device: n.laptop.dev.ID, Port: "Old", Via: [][]byte{n.key[:]}},
			network.PhoneAddr{Addr: netip.MustParseAddrPort("10.98.99.4:2222"), Device: n.server.dev.ID, Port: "SSH", Via: [][]byte{n.key[:]}})
	})
	desk := n.kakel(n.desktop, true, "")
	old := n.kakel(n.laptop, false, "")
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ to, why string }{
		{"10.98.99.250:80", wgNotMapped},
		{"10.98.99.2:8080", wgNotMapped},
		{"10.98.99.2:443", wgNotMapped},
		{"10.98.99.4:2222", wgAway},
	} {
		resetSoon(t, ph, c.to)
		n.logs.await(t, time.Second, "reset phone "+network.IDPrefix(n.pixel.id), "→ "+c.to+": "+c.why)
	}
	for _, c := range []struct{ to, why, says string }{
		{"10.98.99.3:80", wgNotCarried, "doesn't carry it"},
		{"10.98.99.4:80", wgAway, "its kakel isn't on this hub now"},
		{"10.98.99.5:80", wgTooOld, "its kakel is too old for phones"},
	} {
		if page := phonePage(t, ph, "http://"+c.to+"/", http.StatusServiceUnavailable); !strings.Contains(page, c.says) {
			t.Errorf("%s said:\n%s", c.to, page)
		}
		n.logs.await(t, time.Second, "refused phone "+network.IDPrefix(n.pixel.id), "→ "+c.to+": "+c.why, "answered with a page")
	}
	if k := desk.phoneKnocks(); len(k) != 0 {
		t.Errorf("the desktop was knocked for %+v", k)
	}
	if k := old.phoneKnocks(); len(k) != 0 {
		t.Errorf("a kakel without phones=1 was knocked for %+v", k)
	}
	// What is carried still is.
	if got := phoneGet(t, ph, "http://"+t3At+"/"); got != "T3 Code here" {
		t.Fatalf("T3 Code said %q", got)
	}
}

// A kakel that refuses says why; the phone gets the page saying it on
// the entry's own port, a reset on SSH's, and the relay's log the
// reason.
func TestWGPhoneKakelRefuses(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	desk.answer = func(c *NetworkClient, ticket, phone, addr string) {
		_ = c.Refuse(context.Background(), ticket, "Everything is off on this kakel")
	}
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if page := phonePage(t, ph, "http://"+t3At+"/", http.StatusServiceUnavailable); !strings.Contains(page, "its kakel has Everything off") {
		t.Errorf("T3 Code said:\n%s", page)
	}
	n.logs.await(t, time.Second, "refused phone", t3At, "its kakel refused: Everything is off on this kakel", "answered with a page")
	// SSH, on the same kakel, gets a reset: it speaks first.
	resetSoon(t, ph, sshAt)
	n.logs.await(t, time.Second, "reset phone", sshAt, "its kakel refused: Everything is off on this kakel")
}

// A kakel takes 64 phones' knocks waiting at once, beside its 8 for
// kakels: 12 connections opened at once, as two browser tabs open, all
// wait for the kakel together, and all go through.
func TestWGPhoneAllowance(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	const many = 12
	var waiting sync.WaitGroup
	waiting.Add(many)
	all := make(chan struct{})
	go func() { waiting.Wait(); close(all) }()
	var held atomic.Int32
	desk.answer = func(c *NetworkClient, ticket, phone, addr string) {
		held.Add(1)
		waiting.Done()
		// Each waits until all 12 wait: they are held at once.
		select {
		case <-all:
		case <-time.After(8 * time.Second):
		}
		n.bring(context.Background(), c, ticket, addr)
	}
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, many)
	for range many {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := ph.Dial("tcp", sshAt, 10*time.Second)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = c.Close() }()
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := io.WriteString(c, "ping\n"); err != nil {
				errs <- err
				return
			}
			if line, err := bufio.NewReader(c).ReadString('\n'); err != nil || line != "ping\n" {
				errs <- fmt.Errorf("echo %q, %v", line, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	select {
	case <-all:
	default:
		t.Fatalf("only %d of %d knocks waited at once", held.Load(), many)
	}
}

// The 33rd knock of one phone waiting at once on one kakel is reset at
// once, past its share of 32, and the relay's log says why; the 32
// waiting go through.
func TestWGPhoneAllowanceFull(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	release := make(chan struct{})
	var held atomic.Int32
	desk.answer = func(c *NetworkClient, ticket, phone, addr string) {
		held.Add(1)
		select {
		case <-release:
		case <-time.After(8 * time.Second):
		}
		n.bring(context.Background(), c, ticket, addr)
	}
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, WGKnocksPerPhone)
	for range WGKnocksPerPhone {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := ph.Dial("tcp", sshAt, 10*time.Second)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = c.Close() }()
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := io.WriteString(c, "ping\n"); err != nil {
				errs <- err
				return
			}
			if line, err := bufio.NewReader(c).ReadString('\n'); err != nil || line != "ping\n" {
				errs <- fmt.Errorf("echo %q, %v", line, err)
			}
		}()
	}
	waitFor(t, func() bool { return held.Load() == WGKnocksPerPhone })
	resetSoon(t, ph, sshAt)
	n.logs.await(t, time.Second, "reset phone", sshAt, "as many phones' connections waiting as it takes")
	if h := held.Load(); h != WGKnocksPerPhone {
		t.Errorf("the kakel was knocked %d times, not %d", h, WGKnocksPerPhone)
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// delayLink is a TCP proxy to the relay that holds every byte for delay
// each way, as a link to a relay far off.
func delayLink(t *testing.T, to string, delay time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	carry := func(dst, src net.Conn) {
		type chunk struct {
			due time.Time
			b   []byte
		}
		q := make(chan chunk, 4096)
		go func() {
			defer close(q)
			for {
				b := make([]byte, 32<<10)
				k, err := src.Read(b)
				if k > 0 {
					q <- chunk{time.Now().Add(delay), b[:k]}
				}
				if err != nil {
					return
				}
			}
		}()
		for c := range q {
			time.Sleep(time.Until(c.due))
			if _, err := dst.Write(c.b); err != nil {
				break
			}
		}
		_ = dst.Close()
		_ = src.Close()
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				far, err := net.Dial("tcp", to)
				if err != nil {
					_ = c.Close()
					return
				}
				go carry(far, c)
				carry(c, far)
			}()
		}
	}()
	return ln.Addr().String()
}

// ttfb is the median time from asking for url through the phone, on a
// new connection, to the answer's first byte, over tries.
func ttfb(t *testing.T, ph *wgphone.Phone, url string, tries int) time.Duration {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{DialContext: ph.DialContext, DisableKeepAlives: true}, Timeout: 10 * time.Second}
	var took []time.Duration
	for range tries {
		var first time.Time
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(),
			&httptrace.ClientTrace{GotFirstResponseByte: func() { first = time.Now() }}), http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		took = append(took, first.Sub(start))
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	return took[len(took)/2]
}

// The cost of a knock: time to first byte for a page through the relay,
// each on a new connection, with the kakel on the relay's own machine
// (loopback), and with the kakel 7 ms away (a round trip of 7 ms on its
// link to the relay, as from home to picard). Written in the PR of #411.
func TestWGPhoneTiming(t *testing.T) {
	n := newCarryNet(t)
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	// The same page straight from the phone's own computer, for a floor.
	direct := func() time.Duration {
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second}
		var took []time.Duration
		for range 21 {
			var first time.Time
			req, _ := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(),
				&httptrace.ClientTrace{GotFirstResponseByte: func() { first = time.Now() }}), http.MethodGet, "http://"+n.t3+"/", nil)
			start := time.Now()
			r, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			took = append(took, first.Sub(start))
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		return took[len(took)/2]
	}()

	near := n.kakel(n.desktop, true, "")
	phoneGet(t, ph, "http://"+t3At+"/") // warm: the stack, the relay's TLS
	loop := ttfb(t, ph, "http://"+t3At+"/", 21)

	// The kakel again, now 7 ms away: its control socket and each stream
	// it brings go through the delayed link.
	near.stop()
	_, addr := n.running()
	n.kakel(n.desktop, true, delayLink(t, addr, 3500*time.Microsecond))
	phoneGet(t, ph, "http://"+t3At+"/")
	far := ttfb(t, ph, "http://"+t3At+"/", 21)

	t.Logf("time to first byte, median of 21, each on a new connection: straight %v; through the hub, kakel on loopback %v; kakel on a 7 ms link %v",
		direct.Round(10*time.Microsecond), loop.Round(10*time.Microsecond), far.Round(10*time.Microsecond))
	if loop > time.Second || far > 2*time.Second {
		t.Errorf("too slow: %v, %v", loop, far)
	}
	if far < 7*time.Millisecond {
		t.Errorf("through the 7 ms link in %v: the delay didn't take", far)
	}
}

// A WebSocket through the relay stays up while nothing moves on it, for
// as long as KAKEL_PHONE_IDLE says (10m for #411's check), then echoes.
// Unset, the test is skipped: it waits that long.
func TestWGPhoneWebSocketIdle(t *testing.T) {
	idle, err := time.ParseDuration(os.Getenv("KAKEL_PHONE_IDLE"))
	if err != nil {
		t.Skip("set KAKEL_PHONE_IDLE=10m to keep a phone's WebSocket idle that long")
	}
	n := newCarryNet(t)
	n.kakel(n.desktop, true, "")
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), idle+time.Minute)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://"+t3At+"/ws", &websocket.DialOptions{HTTPClient: ph.HTTP(0)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	say := func(what string) {
		t.Helper()
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := ws.Write(wctx, websocket.MessageText, []byte(what)); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if _, b, err := ws.Read(wctx); err != nil || string(b) != what {
			t.Fatalf("%s: %q, %v", what, b, err)
		}
	}
	say("before")
	start := time.Now()
	time.Sleep(idle)
	say("after")
	t.Logf("the WebSocket echoed after %v idle", time.Since(start).Round(time.Second))
}

// endsSoon wants c, open through the phone, ended within a few seconds.
func endsSoon(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || timedOut(err) {
		t.Fatalf("the connection went on: %v", err)
	}
}

// opened is a connection to the echo at addr that has echoed.
func opened(t *testing.T, ph *wgphone.Phone, addr string) net.Conn {
	t.Helper()
	c, err := ph.Dial("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	stillEchoes(t, c)
	return c
}

// A roster that no longer allows an open connection ends it: its relay
// unticked, its address deleted, or leading elsewhere. One still allowed
// goes on through every other change.
func TestWGRosterEndsOpenConnections(t *testing.T) {
	n := newCarryNet(t)
	n.kakel(n.desktop, true, "")
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	// The connection that must go on is T3 Code's WebSocket.
	ws, _, err := websocket.Dial(t.Context(), "ws://"+t3At+"/ws", &websocket.DialOptions{HTTPClient: ph.HTTP(0)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	goesOn := func(after string) {
		t.Helper()
		within, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := ws.Write(within, websocket.MessageText, []byte(after)); err != nil {
			t.Fatalf("after %s: %v", after, err)
		}
		if _, b, err := ws.Read(within); err != nil || string(b) != after {
			t.Fatalf("after %s: %q, %v", after, b, err)
		}
	}
	ssh := func(r *network.Roster) *network.PhoneAddr { return &r.PhoneAddrs[1] }

	c := opened(t, ph, sshAt)
	n.push(func(r *network.Roster) { r.PhoneNames = true; ssh(r).Name = "ssh.desktop.kakel" })
	n.push(func(r *network.Roster) { ssh(r).Via = append(ssh(r).Via, randKey(t)) })
	stillEchoes(t, c)
	goesOn("names")
	n.push(func(r *network.Roster) { ssh(r).Via = [][]byte{} })
	endsSoon(t, c)
	n.logs.await(t, time.Second, "ended phone "+network.IDPrefix(n.pixel.id), sshAt, wgNotCarried)
	goesOn("untick")

	n.push(func(r *network.Roster) { ssh(r).Via = [][]byte{n.key[:]} })
	c = opened(t, ph, sshAt)
	n.push(func(r *network.Roster) { ssh(r).Port = "Notes" })
	endsSoon(t, c)
	n.logs.await(t, time.Second, "ended phone", sshAt, "leads elsewhere now")
	goesOn("another port")

	c = opened(t, ph, sshAt)
	n.push(func(r *network.Roster) { r.PhoneAddrs = slices.Delete(r.PhoneAddrs, 1, 2) })
	endsSoon(t, c)
	n.logs.await(t, time.Second, "ended phone", sshAt, wgNotMapped)
	goesOn("delete")

	s, _ := n.running()
	w := s.wireGuard()
	waitFor(t, func() bool {
		w.carryMu.Lock()
		defer w.carryMu.Unlock()
		return len(w.carries) == 1
	})
}

// randKey is 32 random bytes.
func randKey(t *testing.T) []byte {
	t.Helper()
	_, pub := wgKey(t)
	return pub[:]
}

// A connection still held for its kakel as the roster takes its relay
// away is answered as that roster says, at once, and the kakel's late
// stream goes nowhere.
func TestWGRosterEndsHeldConnections(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	knocked := make(chan struct{}, 1)
	desk.answer = func(*NetworkClient, string, string, string) { knocked <- struct{}{} }
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		status int
		err    error
	}
	got := make(chan answer, 1)
	start := time.Now()
	go func() {
		r, err := ph.HTTP(10 * time.Second).Get("http://" + t3At + "/")
		if err != nil {
			got <- answer{err: err}
			return
		}
		_ = r.Body.Close()
		got <- answer{status: r.StatusCode}
	}()
	select {
	case <-knocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the kakel wasn't knocked")
	}
	n.push(func(r *network.Roster) { r.PhoneAddrs[0].Via = [][]byte{} })
	if a := <-got; a.err != nil || a.status != http.StatusServiceUnavailable {
		t.Fatalf("it was answered %+v", a)
	}
	if took := time.Since(start); took > WGAnswerLimit-time.Second {
		t.Fatalf("the phone waited %v, for the kakel", took)
	}
	n.logs.await(t, time.Second, "refused phone", t3At, wgNotCarried)
}

// A phone taken off the roster opens nothing while its peer is still there,
// which it is for a moment, so that the resets reach it.
func TestWGRemovedPhoneOpensNothingMeanwhile(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := phoneGet(t, ph, "http://"+t3At+"/"); got != "T3 Code here" {
		t.Fatalf("T3 Code said %q", got)
	}
	knocks := len(desk.phoneKnocks())
	s, _ := n.running()
	var dialed error
	s.wg.mu.Lock()
	works := s.wg.ipcSet
	s.wg.ipcSet = func(set string) error {
		// The roster is in, and the peer not yet gone.
		c, err := ph.Dial("tcp", t3At, 2*time.Second)
		if err == nil {
			_ = c.Close()
		}
		dialed = err
		return works(set)
	}
	s.wg.mu.Unlock()
	n.push(func(r *network.Roster) { r.Phones = nil })
	n.logs.await(t, 5*time.Second, "phone "+network.IDPrefix(n.pixel.id), "a peer no more")
	s.wg.mu.Lock()
	defer s.wg.mu.Unlock()
	if dialed == nil || timedOut(dialed) {
		t.Errorf("a phone taken off wasn't reset: %v", dialed)
	}
	n.logs.await(t, time.Second, "reset "+n.pixel.addr.String(), "removed, or has a new key")
	if got := len(desk.phoneKnocks()); got != knocks {
		t.Errorf("the desktop was knocked %d times for a phone taken off", got-knocks)
	}
}

// A phone given a new key keeps its address, so the roster alone can't
// tell the old key by it. The old one opens nothing while its peer stays
// for the resets, nor after a set that failed, and the new one works once
// a set takes.
func TestWGReplacedKeyOpensNothingMeanwhile(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := phoneGet(t, ph, "http://"+t3At+"/"); got != "T3 Code here" {
		t.Fatalf("T3 Code said %q", got)
	}
	knocks := len(desk.phoneKnocks())
	s, _ := n.running()
	dial := func(when string) {
		c, err := ph.Dial("tcp", t3At, 2*time.Second)
		if err == nil {
			_ = c.Close()
		}
		if err == nil || timedOut(err) {
			t.Errorf("the old key wasn't reset %s: %v", when, err)
		}
	}
	s.wg.mu.Lock()
	works := s.wg.ipcSet
	s.wg.retryAfter = time.Hour
	s.wg.ipcSet = func(string) error {
		dial("before its peer went")
		return errors.New("no set today")
	}
	s.wg.mu.Unlock()
	fresh := newTestPhone(t, n.pixel.addr.String())
	fresh.id = n.pixel.id
	n.push(func(r *network.Roster) { r.Phones = []network.Phone{fresh.entry()} })
	n.logs.await(t, 5*time.Second, "set the phones' peers", "no set today")
	dial("after a set that failed")
	if got := len(desk.phoneKnocks()); got != knocks {
		t.Errorf("the desktop was knocked %d times for the old key", got-knocks)
	}
	s.wg.mu.Lock()
	s.wg.ipcSet = works
	s.wg.mu.Unlock()
	s.syncPhones(" again")
	now := n.up(fresh)
	if err := now.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := phoneGet(t, now, "http://"+t3At+"/"); got != "T3 Code here" {
		t.Fatalf("with the new key, T3 Code said %q", got)
	}
}

// A stream its kakel ends is ended for the phone at once, not when it
// next sends something.
func TestWGKakelEndsAConnection(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	brought := make(chan net.Conn, 1)
	desk.answer = func(c *NetworkClient, ticket, _, _ string) {
		if stream, err := c.Accept(context.Background(), ticket, "phone"); err == nil {
			brought <- stream
		}
	}
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	c, err := ph.Dial("tcp", sshAt, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = (<-brought).Close()
	endsSoon(t, c)
}

// A web page whose name has SSH in it is no SSH: it gets its page, and a
// link on the start page.
func TestWGAWebPageNamedForSSH(t *testing.T) {
	for _, c := range []struct {
		port, at string
		ssh      bool
	}{{"Web SSH console", "10.98.99.4:8080", false}, {"SSH", "10.98.99.4:2222", true}, {"Shell", "10.98.99.4:22", true}, {"ssh keys", "10.98.99.4:80", false}} {
		if got := sshLike(network.PhoneAddr{Port: c.port, Addr: netip.MustParseAddrPort(c.at)}); got != c.ssh {
			t.Errorf("%s at %s: SSH %v", c.port, c.at, got)
		}
	}
}
