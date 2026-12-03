//go:build !js

package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// started is a relay on a port of the test's, and its URL.
func started(t *testing.T) (*Server, URL) {
	t.Helper()
	s := NewServer(NewSecret())
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	u, err := ParseURL(ts.URL + "/k/" + s.secret)
	if err != nil {
		t.Fatal(err)
	}
	return s, u
}

// states gathers what a listener says of its place on the relay.
type states struct {
	mu   sync.Mutex
	errs []error
	more chan struct{}
}

func newStates() *states { return &states{more: make(chan struct{}, 64)} }

func (s *states) tell(_ string, err error) {
	s.mu.Lock()
	s.errs = append(s.errs, err)
	s.mu.Unlock()
	s.more <- struct{}{}
}

// next waits for the next thing said.
func (s *states) next(t *testing.T) error {
	t.Helper()
	select {
	case <-s.more:
	case <-time.After(10 * time.Second):
		t.Fatal("the listener said nothing")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.errs[len(s.errs)-1]
}

// hosted serves through u under code, and waits until it is registered.
func hosted(t *testing.T, u URL, code, token string) (*Listener, *states) {
	t.Helper()
	st := newStates()
	l, err := Listen(HostConfig{Relay: u, Code: code, Token: token, OnState: st.tell})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if err := st.next(t); err != nil {
		t.Fatalf("registering: %v", err)
	}
	return l, st
}

func TestAWindowConnectingReachesTheOneServedUnderItsCode(t *testing.T) {
	s, u := started(t)
	// Reached from this machine with no proxy in between.
	s.SetProxies(nil)
	code := NewCode()
	l, _ := hosted(t, u, code, NewToken())

	type got struct {
		c   net.Conn
		err error
	}
	accepted := make(chan got, 1)
	go func() {
		c, err := l.Accept()
		accepted <- got{c, err}
	}()
	near, err := Join(context.Background(), Link{Relay: u, Code: code}, Dialer{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = near.Close() }()
	a := <-accepted
	if a.err != nil {
		t.Fatal(a.err)
	}
	far := a.c
	defer func() { _ = far.Close() }()

	// Both ways, and more than one message's worth.
	big := bytes.Repeat([]byte("kakel "), 50000)
	go func() { _, _ = near.Write(big) }()
	back := make([]byte, len(big))
	if _, err := io.ReadFull(far, back); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back, big) {
		t.Fatal("what arrived is not what was sent")
	}
	go func() { _, _ = far.Write([]byte("hello")) }()
	hello := make([]byte, 5)
	if _, err := io.ReadFull(near, hello); err != nil || string(hello) != "hello" {
		t.Fatalf("read %q, %v", hello, err)
	}
	if !strings.Contains(far.RemoteAddr().String(), "127.0.0.1 through ") {
		t.Errorf("the served end says it came from %q", far.RemoteAddr())
	}
	if want := code + " on " + u.Host(); near.RemoteAddr().String() != want {
		t.Errorf("the connecting end says it reached %q, not %q", near.RemoteAddr(), want)
	}

	// One end closing ends the other.
	_ = near.Close()
	_ = far.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := far.Read(make([]byte, 1)); err == nil {
		t.Fatal("the served end read on after the other closed")
	}
}

func TestACodeNobodyServesIsSaidSo(t *testing.T) {
	_, u := started(t)
	_, err := Join(context.Background(), Link{Relay: u, Code: "AAAA-BBBB"}, Dialer{})
	if err == nil || !strings.Contains(err.Error(), "no kakel has code AAAA-BBBB") {
		t.Fatalf("got %v", err)
	}
}

func TestAWrongSecretIsSaidPlainly(t *testing.T) {
	s, u := started(t)
	wrong, err := ParseURL(strings.Replace(u.String(), s.secret, "nottheone12345678", 1))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Join(context.Background(), Link{Relay: wrong, Code: "AAAA-BBBB"}, Dialer{})
	if err == nil || !strings.Contains(err.Error(), "check its secret") {
		t.Fatalf("got %v", err)
	}
	st := newStates()
	l, err := Listen(HostConfig{Relay: wrong, Code: "AAAA-BBBB", Token: NewToken(), OnState: st.tell})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if err := st.next(t); err == nil || !strings.Contains(err.Error(), "check its secret") {
		t.Fatalf("registering said %v", err)
	}
}

func TestACodeHeldByAnotherWindowIsRefused(t *testing.T) {
	_, u := started(t)
	code := NewCode()
	hosted(t, u, code, NewToken())
	st := newStates()
	l, err := Listen(HostConfig{Relay: u, Code: code, Token: NewToken(), OnState: st.tell})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if err := st.next(t); err == nil || !strings.Contains(err.Error(), "in use by another kakel") {
		t.Fatalf("got %v", err)
	}
}

func TestTheSameWindowComingBackTakesItsCodeBack(t *testing.T) {
	_, u := started(t)
	code, token := NewCode(), NewToken()
	_, first := hosted(t, u, code, token)
	second, _ := hosted(t, u, code, token)
	// The first is let go of, and says so as it tries again.
	if err := first.next(t); err == nil {
		t.Fatal("the first said it was registered")
	}
	go func() {
		if c, err := second.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	c, err := Join(context.Background(), Link{Relay: u, Code: code}, Dialer{})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}

func TestAServedWindowReachesTheRelayAgainOnItsOwn(t *testing.T) {
	old := tryAgainAfter
	tryAgainAfter = []time.Duration{50 * time.Millisecond}
	t.Cleanup(func() { tryAgainAfter = old })

	_, u := started(t)
	// The network, as a set of connections the test can cut.
	var mu sync.Mutex
	var made []net.Conn
	d := Dialer{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err == nil {
			mu.Lock()
			made = append(made, c)
			mu.Unlock()
		}
		return c, err
	}}
	code := NewCode()
	st := newStates()
	l, err := Listen(HostConfig{Relay: u, Code: code, Token: NewToken(), Dialer: d, OnState: st.tell})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if err := st.next(t); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	for _, c := range made {
		_ = c.Close()
	}
	mu.Unlock()
	if err := st.next(t); err == nil {
		t.Fatal("losing the relay said nothing wrong")
	}
	// The relay may still think the old one is there: the token is what
	// gets the code back all the same.
	if err := st.next(t); err != nil {
		t.Fatalf("registering again: %v", err)
	}
	go func() {
		if c, err := l.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	c, err := Join(context.Background(), Link{Relay: u, Code: code}, Dialer{})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}

func TestAServedWindowThatNeverAnswersIsGivenUpOn(t *testing.T) {
	old := answerWithin
	answerWithin = 200 * time.Millisecond
	_, u := started(t)
	answerWithin = old
	code := NewCode()
	// Registered by hand, reading nothing: the knocks go nowhere.
	ws, err := Dialer{}.open(context.Background(), u.to(doorHost)+"?code="+code,
		http.Header{tokenHeader: {NewToken()}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	_, err = Join(context.Background(), Link{Relay: u, Code: code}, Dialer{})
	if err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("got %v", err)
	}
}

func TestCodesReadAsTyped(t *testing.T) {
	for in, want := range map[string]string{
		"abcd-efgh": "ABCD-EFGH", "ABCDEFGH": "ABCD-EFGH", " ab cd ef gh ": "ABCD-EFGH",
		"oo11-iill": "0011-1111",
	} {
		got, err := ParseCode(in)
		if err != nil || got != want {
			t.Errorf("ParseCode(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "ABC", "ABCD-EFGHJ", "ABCD-EFG!", "UUUU-UUUU"} {
		if _, err := ParseCode(bad); err == nil {
			t.Errorf("ParseCode(%q) took it", bad)
		}
	}
	for range 100 {
		c := NewCode()
		if got, err := ParseCode(c); err != nil || got != c {
			t.Fatalf("a new code %q reads as %q, %v", c, got, err)
		}
	}
}

func TestRelayURLsReadAsTyped(t *testing.T) {
	for in, want := range map[string]string{
		"relay.example.com/k/abc":                 "https://relay.example.com/k/abc",
		"https://Relay.Example.com/k/abc/":        "https://relay.example.com/k/abc",
		"wss://relay.example.com:8443/x/k/abc":    "https://relay.example.com:8443/x/k/abc",
		"http://127.0.0.1:8080/k/abc#ABCD-EFGH":   "http://127.0.0.1:8080/k/abc",
		"https://user:pw@relay.example.com/k/abc": "https://relay.example.com/k/abc",
	} {
		got, err := ParseURL(in)
		if err != nil || got.String() != want {
			t.Errorf("ParseURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "relay.example.com", "https://relay.example.com/k/", "ftp://x/k/abc", "https:///k/abc", "https://r/k/a/b"} {
		if _, err := ParseURL(bad); err == nil {
			t.Errorf("ParseURL(%q) took it", bad)
		}
	}
	l, err := ParseLink("relay.example.com/k/abc#abcd efgh")
	if err != nil {
		t.Fatal(err)
	}
	if l.String() != "https://relay.example.com/k/abc#ABCD-EFGH" || l.Shown() != "ABCD-EFGH on relay.example.com" {
		t.Errorf("got %q, shown %q", l, l.Shown())
	}
	if !IsLink(l.String()) || IsLink("host:2222") {
		t.Error("IsLink cannot tell a link from an address")
	}
	if l.KnownAs() != "[abcd-efgh.relay.example.com]:443" && l.KnownAs() != "abcd-efgh.relay.example.com:443" {
		t.Errorf("known as %q", l.KnownAs())
	}
}

func TestTheSecretIsKept(t *testing.T) {
	path := t.TempDir() + "/secret"
	a, err := keptSecret(path, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := keptSecret(path, false)
	if err != nil || a != b {
		t.Fatalf("%q then %q, %v", a, b, err)
	}
	c, err := keptSecret(path, true)
	if err != nil || c == a {
		t.Fatalf("a new secret was %q, %v", c, err)
	}
}

func TestMainPrintsItsURL(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- Main(ctx, []string{"-relay", "-listen", "127.0.0.1:0"}, t.TempDir(), &out) }()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), "/k/") {
		if time.Now().After(deadline) {
			t.Fatalf("printed %q", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// syncBuffer is a buffer written by one goroutine and read by another.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestAProxyOnThisMachineIsBelievedOnlyForWhatItAdded(t *testing.T) {
	s := NewServer(NewSecret())
	from := func(peer string, header ...string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = peer
		for i := 0; i < len(header); i += 2 {
			r.Header.Add(header[i], header[i+1])
		}
		return s.clientAddr(r)
	}
	for _, c := range []struct {
		what, peer string
		header     []string
		want       string
	}{
		{"behind a proxy here", "127.0.0.1:5555", []string{"X-Forwarded-For", "10.0.0.5, 203.0.113.9"}, "203.0.113.9"},
		{"what the caller made up before it", "127.0.0.1:5555", []string{"X-Forwarded-For", "127.0.0.1, 203.0.113.9"}, "203.0.113.9"},
		{"over two lines", "[::1]:5555", []string{"X-Forwarded-For", "10.0.0.5", "X-Forwarded-For", "2001:db8::7"}, "2001:db8::7"},
		{"with a port", "127.0.0.1:5555", []string{"X-Forwarded-For", "[2001:db8::7]:443"}, "2001:db8::7"},
		{"as X-Real-IP", "127.0.0.1:5555", []string{"X-Real-IP", "198.51.100.3"}, "198.51.100.3"},
		{"X-Forwarded-For before X-Real-IP", "127.0.0.1:5555", []string{"X-Real-IP", "198.51.100.3", "X-Forwarded-For", "203.0.113.9"}, "203.0.113.9"},
		{"a caller on this machine, through the proxy", "127.0.0.1:5555", []string{"X-Forwarded-For", "127.0.0.1"}, "127.0.0.1"},
		{"from afar, with the header", "198.51.100.7:5555", []string{"X-Forwarded-For", "203.0.113.9", "X-Real-IP", "203.0.113.9"}, "198.51.100.7"},
		{"a mapped address", "[::ffff:198.51.100.7]:5555", nil, "198.51.100.7"},
		// What cannot be told is said to be so, and is never the proxy's.
		{"a proxy that says nothing", "127.0.0.1:5555", nil, ""},
		{"a proxy that says nonsense", "127.0.0.1:5555", []string{"X-Forwarded-For", "203.0.113.9, unknown"}, ""},
		{"a proxy whose X-Real-IP is nonsense", "127.0.0.1:5555", []string{"X-Real-IP", "somewhere"}, ""},
		{"an empty header", "127.0.0.1:5555", []string{"X-Forwarded-For", ""}, ""},
		{"no address at all", "pipe", nil, ""},
	} {
		if got := from(c.peer, c.header...); got != c.want {
			t.Errorf("%s: %q, not %q", c.what, got, c.want)
		}
	}

	// A proxy on another machine is believed once it is named, and this
	// machine no longer is.
	far, err := ParseProxies("10.0.0.2, 192.168.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	s.SetProxies(far)
	if got := from("10.0.0.2:80", "X-Forwarded-For", "203.0.113.9"); got != "203.0.113.9" {
		t.Errorf("a proxy named: %q", got)
	}
	if got := from("192.168.4.4:80", "X-Forwarded-For", "203.0.113.9, 192.168.1.1"); got != "203.0.113.9" {
		t.Errorf("two proxies named: %q", got)
	}
	if got := from("127.0.0.1:80", "X-Forwarded-For", "203.0.113.9"); got != "127.0.0.1" {
		t.Errorf("this machine, not named: %q", got)
	}
	none, err := ParseProxies("none")
	if err != nil {
		t.Fatal(err)
	}
	s.SetProxies(none)
	if got := from("10.0.0.2:80", "X-Forwarded-For", "203.0.113.9"); got != "10.0.0.2" {
		t.Errorf("trusting none: %q", got)
	}
	for _, bad := range []string{"", " , ", "example.com", "10.0.0.0/33"} {
		if _, err := ParseProxies(bad); err == nil {
			t.Errorf("%q was taken for proxies", bad)
		}
	}
}

// A host hears the far end's address with each stream: as it is shown,
// and alone, for whatever counts callers by it. One the relay could not
// tell is none, not the relay's own.
func TestAStreamSaysTheAddressItCameFrom(t *testing.T) {
	for from, want := range map[string]string{
		"203.0.113.9":      "203.0.113.9",
		"::ffff:10.0.0.1":  "10.0.0.1",
		"":                 "",
		"127.0.0.1:5":      "",
		"somebody's house": "",
	} {
		a := farFrom(from, "relay.example.com")
		if a.FarHost() != want {
			t.Errorf("%q: FarHost %q, not %q", from, a.FarHost(), want)
		}
		shown := want
		if shown == "" {
			shown = "somewhere"
		}
		if a.String() != shown+" through relay.example.com" {
			t.Errorf("%q: shown as %q", from, a)
		}
	}
}

func TestAProxyThatDropsTheUpgradeIsSaidSo(t *testing.T) {
	_, u := started(t)
	resp, err := http.Get(u.to(doorJoin + "/AAAA-BBBB"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUpgradeRequired || !strings.Contains(string(b), "Upgrade and Connection") {
		t.Fatalf("%s: %s", resp.Status, b)
	}
}

func TestGuessingCodesIsSlowedDown(t *testing.T) {
	_, u := started(t)
	var err error
	for i := 0; i <= mostMisses; i++ {
		_, err = Join(context.Background(), Link{Relay: u, Code: NewCode()}, Dialer{})
	}
	if err == nil || !strings.Contains(err.Error(), "wait a minute") {
		t.Fatalf("got %v", err)
	}
}

func TestOneAddressCannotTakeEveryPlace(t *testing.T) {
	s := NewServer(NewSecret())
	for range mostHostsFrom {
		s.hosts[NewCode()] = &host{from: "192.0.2.1"}
	}
	if why, _ := s.mayRegister(NewCode(), NewToken(), "192.0.2.1"); why == "" {
		t.Error("one more from the same address was let in")
	}
	if why, _ := s.mayRegister(NewCode(), NewToken(), "192.0.2.2"); why != "" {
		t.Errorf("another address was turned away: %s", why)
	}
}

func TestAWindowWithNoPlaceLeftSaysItIsBusy(t *testing.T) {
	_, u := started(t)
	code := NewCode()
	hosted(t, u, code, NewToken())
	link := Link{Relay: u, Code: code}
	// Brought but never accepted, each holds one of the window's places.
	for range mostWaiting {
		c, err := Join(t.Context(), link, Dialer{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := Join(ctx, link, Dialer{})
	if err == nil || !strings.Contains(err.Error(), "try again") {
		t.Fatalf("one more was told %v", err)
	}
}

func TestANewCodeIsTakenAtOnce(t *testing.T) {
	_, u := started(t)
	code := NewCode()
	l, st := hosted(t, u, code, NewToken())
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	fresh := NewCode()
	if err := l.SetCode(fresh); err != nil {
		t.Fatal(err)
	}
	if err := st.next(t); err != nil {
		t.Fatalf("registering under the new code: %v", err)
	}
	if l.Code() != fresh {
		t.Fatalf("the code is %s", l.Code())
	}
	c, err := Join(context.Background(), Link{Relay: u, Code: fresh}, Dialer{})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if _, err := Join(context.Background(), Link{Relay: u, Code: code}, Dialer{}); err == nil {
		t.Fatal("the old code still let a window through")
	}
}
