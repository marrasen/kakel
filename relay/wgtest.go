//go:build !js

package relay

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"time"

	"github.com/marrasen/kakel/network"
)

// The wgtest door (review/phones-plan.md, "The relay"): an admin kakel
// gets a WireGuard peer for a minute that reaches only the relay's own
// test page, to try the relay's UDP port from where it is, or to have
// another relay try it from outside (wgprobe.go).

// netWGTest is the door that adds a test peer.
const netWGTest = "wgtest"

const (
	// wgTestLife is how long a test peer lives.
	wgTestLife = 60 * time.Second
	// wgTestsAtOnce is how many test peers a relay holds at once, and
	// wgTestsBy how many of them one kakel holds.
	wgTestsAtOnce = 32
	wgTestsBy     = 4
)

var (
	// wgTestRange is where the test peers' addresses are: outside the
	// phones' range, so a test peer can never pass for a phone.
	wgTestRange = netip.MustParsePrefix("10.98.97.0/24")
	// wgTestPageAt is the one address and port a test peer reaches.
	wgTestPageAt = netip.AddrPortFrom(tunnelSelf, 80)
)

// WGTestPage is what the test page answers, a line of plain text.
const WGTestPage = "kakel's relay: this WireGuard tunnel works.\n"

// WGTestAsk is what the wgtest door takes: the test peer's WireGuard
// public key.
type WGTestAsk struct {
	Key []byte `json:"key"`
}

// WGTest is what the wgtest door answers: the test peer's address in
// the tunnel, and when the peer goes (Unix seconds).
type WGTest struct {
	Addr    netip.Addr `json:"addr"`
	Expires int64      `json:"expires"`
}

// wgTest is a test peer the relay holds.
type wgTest struct {
	addr  netip.Addr
	by    string
	timer *time.Timer
}

// errWGTestBusy is addTest's error when the relay, or the kakel, holds
// as many test peers as it may.
var errWGTestBusy = errors.New("too many WireGuard tests at once; try again in a minute")

// testRefused is a test refused for its key, or as the relay's
// WireGuard stopped. Its text names no key.
type testRefused struct{ why string }

func (e *testRefused) Error() string { return e.why }

// serveWGTest adds a test peer, for an admin kakel.
func (s *NetworkServer) serveWGTest(w http.ResponseWriter, r *http.Request, c caller) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "wgtest takes POST", http.StatusMethodNotAllowed)
		return
	}
	if !c.isAdmin() {
		s.logf("network relay: WireGuard: refused %s's test: not an admin kakel", callerName(c))
		http.Error(w, "only an admin kakel tests the relay's WireGuard", http.StatusForbidden)
		return
	}
	wg := s.wireGuard()
	if wg == nil {
		http.Error(w, "this relay runs no WireGuard: start it with -wireguard-listen", http.StatusNotFound)
		return
	}
	who := network.IDPrefix(c.device.ID) + "…"
	var ask WGTestAsk
	if !readBody(w, r, 4<<10, &ask) {
		s.logf("network relay: WireGuard: refused %s's test: the request is not what wgtest takes", who)
		return
	}
	if len(ask.Key) != 32 {
		s.logf("network relay: WireGuard: refused %s's test: a key of %d bytes, not 32", who, len(ask.Key))
		http.Error(w, "wgtest takes a WireGuard public key of 32 bytes", http.StatusBadRequest)
		return
	}
	var key [32]byte
	copy(key[:], ask.Key)
	addr, until, err := s.addTest(wg, key, c.device.ID)
	var refused *testRefused
	switch {
	case errors.Is(err, errWGTestBusy):
		s.logf("network relay: WireGuard: refused %s's test: %v", who, err)
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	case errors.As(err, &refused):
		s.logf("network relay: WireGuard: refused %s's test: %v", who, err)
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case err != nil:
		// addTest logged it.
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	answerJSON(w, http.StatusOK, WGTest{Addr: addr, Expires: until.Unix()})
}

// addTest adds the test peer key for the kakel by, for w.testLife, and
// returns its address and when it goes.
func (s *NetworkServer) addTest(w *relayWG, key [32]byte, by string) (netip.Addr, time.Time, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case key == w.pub:
		return netip.Addr{}, time.Time{}, &testRefused{"that is the relay's own WireGuard key"}
	case w.peers[key] != (wgPeer{}):
		return netip.Addr{}, time.Time{}, &testRefused{"that key is a phone's: a test takes a key of its own"}
	case w.tests[key] != nil:
		return netip.Addr{}, time.Time{}, &testRefused{"that key is a test peer already"}
	}
	used := map[netip.Addr]bool{}
	mine := 0
	for _, t := range w.tests {
		used[t.addr] = true
		if t.by == by {
			mine++
		}
	}
	if len(w.tests) >= wgTestsAtOnce || mine >= wgTestsBy {
		return netip.Addr{}, time.Time{}, errWGTestBusy
	}
	var addr netip.Addr
	for a := wgTestRange.Addr().Next().Next(); wgTestRange.Contains(a) && a.As4()[3] != 255; a = a.Next() {
		if !used[a] {
			addr = a
			break
		}
	}
	if !addr.IsValid() {
		return netip.Addr{}, time.Time{}, errWGTestBusy
	}
	select {
	case <-w.stop:
		return netip.Addr{}, time.Time{}, &testRefused{"the relay's WireGuard stopped"}
	default:
	}
	if err := w.ipcSet(fmt.Sprintf("public_key=%s\nreplace_allowed_ips=true\nallowed_ip=%s/32\n", hex.EncodeToString(key[:]), addr)); err != nil {
		// What the device holds is unsure: the next roster sets every
		// peer again.
		w.unsure = true
		s.retrySoon(w)
		s.logf("network relay: WireGuard: add a test peer for %s…: %v", network.IDPrefix(by), err)
		return netip.Addr{}, time.Time{}, fmt.Errorf("the relay could not add the test peer: %w", err)
	}
	t := &wgTest{addr: addr, by: by}
	t.timer = time.AfterFunc(w.testLife, func() { s.endTest(w, key, t) })
	w.tests[key] = t
	s.logf("network relay: WireGuard: a test peer at %s for %v, for %s…", addr, w.testLife, network.IDPrefix(by))
	return addr, time.Now().Add(w.testLife), nil
}

// endTest removes the test peer t, unless it went already.
func (s *NetworkServer) endTest(w *relayWG, key [32]byte, t *wgTest) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.tests[key] != t {
		return
	}
	delete(w.tests, key)
	select {
	case <-w.stop:
		return
	default:
	}
	w.stack.CloseFrom(t.addr)
	if err := w.ipcSet(fmt.Sprintf("public_key=%s\nremove=true\n", hex.EncodeToString(key[:]))); err != nil {
		w.unsure = true
		s.retrySoon(w)
		s.logf("network relay: WireGuard: remove the test peer at %s: %v; every peer is set again in %v", t.addr, err, w.retryAfter)
		return
	}
	w.stack.CloseFrom(t.addr)
}

// serveTestPage answers a test peer's one HTTP request with WGTestPage.
func serveTestPage(req *WGRequest) {
	c, err := req.Accept()
	if err != nil {
		return
	}
	go func() {
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		r, err := http.ReadRequest(bufio.NewReader(io.LimitReader(c, 8<<10)))
		if err != nil {
			return
		}
		_ = r.Body.Close()
		_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\n"+
			"Cache-Control: no-store\r\nConnection: close\r\n\r\n%s", len(WGTestPage), WGTestPage)
	}()
}

// WGTest adds a test peer with the WireGuard public key key on the
// relay, for a minute: it reaches only http://10.98.99.1/, from the
// address the answer gives. Only an admin kakel may.
func (c *NetworkClient) WGTest(ctx context.Context, key []byte) (WGTest, error) {
	var out WGTest
	if _, err := c.do(ctx, http.MethodPost, netWGTest, WGTestAsk{Key: key}, &out); err != nil {
		return WGTest{}, err
	}
	if !wgTestRange.Contains(out.Addr) {
		return WGTest{}, fmt.Errorf("network relay %s: a test address outside %s", c.where(), wgTestRange)
	}
	return out, nil
}
