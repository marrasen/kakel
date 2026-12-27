//go:build !js

package phoneconn

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/serve"
)

// Two computers behind the hub are reached, each by its own connection, and
// each gives its own name, which the browser keeps: opened again with the
// hub saying one is offline, the page still has its name.
func TestThePageReachesEachComputerAndKeepsItsName(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	nas := newComputer(t, h, "nas-id", "nas", key.PublicKey())
	h.set(nil, "laptop-id", "nas-id")
	store := newMemStore()
	p := openPage(t, h, Config{Key: key, Store: store})
	v := p.await(func(v View) string {
		for _, want := range [][2]string{{"laptop-id", "laptop"}, {"nas-id", "nas"}} {
			c, _ := of(v, want[0])
			if c.State.Kind != Open || c.Name != want[1] || c.Window == nil || len(c.Opens) != 1 {
				return "waiting for " + want[1] + " to be open, named, with its terminal"
			}
		}
		return ""
	})
	if !v.Hub.Answered || v.Hub.At.IsZero() {
		t.Errorf("the hub stands as %+v", v.Hub)
	}
	nas.rename("nas in the hall")
	p.await(func(v View) string {
		if c, _ := of(v, "nas-id"); c.Name != "nas in the hall" {
			return "waiting for the new name"
		}
		return ""
	})

	// Opened again, with the nas gone from the hub: it has the name it
	// had.
	nas.stop()
	h.set(func(l *Listed) {
		if l.ID == "nas-id" {
			l.Online, l.Seen = false, time.UnixMilli(1_700_000_000_000)
		}
	}, "laptop-id", "nas-id")
	again := openPage(t, h, Config{Key: key, Store: store})
	v = again.awaitKinds(map[string]Kind{"laptop-id": Open, "nas-id": Offline})
	c, _ := of(v, "nas-id")
	if c.Name != "nas in the hall" || !c.State.Seen.Equal(time.UnixMilli(1_700_000_000_000)) {
		t.Fatalf("the nas offline is %q, seen %v", c.Name, c.State.Seen)
	}
	if _, reached := h.counts(); reached["nas-id"] != 1 {
		t.Errorf("the nas offline was reached for %d times in all, not once", reached["nas-id"])
	}
}

// The hub is asked for its list as the page comes into sight and every
// little while in sight, and never out of it: then nothing is tried at all.
func TestTheHubIsAskedOnlyInSight(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key, Poll: 100 * time.Millisecond})
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	time.Sleep(450 * time.Millisecond)
	if asked, _ := h.counts(); asked < 3 {
		t.Fatalf("in sight, the hub was asked %d times in 450 ms, at 100 ms", asked)
	}
	p.Sight(false)
	time.Sleep(50 * time.Millisecond)
	before, _ := h.counts()
	// Gone meanwhile: nothing tries it while the page is out of sight.
	h.set(nil, "laptop-id", "nas-id")
	time.Sleep(500 * time.Millisecond)
	after, reached := h.counts()
	if after != before || reached["nas-id"] != 0 {
		t.Fatalf("out of sight, the hub was asked %d times more, and the nas reached %d times", after-before, reached["nas-id"])
	}
	if p.View().InSight {
		t.Error("the page is in sight in its view")
	}
	start := time.Now()
	p.Sight(true)
	p.await(func(v View) string {
		if _, ok := of(v, "nas-id"); !ok {
			return "waiting for the hub's new list"
		}
		return ""
	})
	if took := time.Since(start); took > 90*time.Millisecond {
		t.Errorf("back in sight, the hub was asked after %v, not at once", took)
	}
}

// A computer that goes away is tried again, waiting longer each time up to a
// limit, and reached again as it comes back, also after kakel there started
// again: the terminal the phone had open is found by its window and title.
func TestAComputerThatGoesIsReachedAgain(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	newComputer(t, h, "nas-id", "nas", key.PublicKey())
	h.set(nil, "laptop-id", "nas-id")
	p := openPage(t, h, Config{Key: key})
	v := p.awaitKinds(map[string]Kind{"laptop-id": Open, "nas-id": Open})
	lap, _ := of(v, "laptop-id")
	p.Keep("laptop-id", lap.Opens[0])
	if o, ok := p.Kept("laptop-id"); !ok || o.ID != "p1" {
		t.Fatalf("the terminal kept is %+v, %v", o, ok)
	}

	laptop.stop()
	v = p.awaitKinds(map[string]Kind{"laptop-id": Lost, "nas-id": Open})
	if c, _ := of(v, "laptop-id"); c.State.Next.IsZero() {
		t.Errorf("lost, it is tried again at %v", c.State.Next)
	}
	time.Sleep(time.Second)
	_, reached := h.counts()
	// 50, 100, 200, 400, 400... ms: some seven tries a second at most.
	if n := reached["laptop-id"]; n < 3 || n > 9 {
		t.Errorf("gone for a second, the laptop was tried %d times", n)
	}
	if n := reached["nas-id"]; n != 1 {
		t.Errorf("the nas, there all along, was reached %d times", n)
	}

	laptop.restart()
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	o, ok := p.Kept("laptop-id")
	if !ok || o.ID != "p1-again" || o.Label != "~" {
		t.Fatalf("after the restart, the terminal kept is %+v, %v", o, ok)
	}
}

// After sleep the connections are tried as the page comes into sight: one
// that doesn't answer is taken for lost and opened again at once, without
// waiting for the network to say it is gone.
func TestTheConnectionsAreTriedAsThePageComesBack(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	var cut func()
	// The laptop's streams go through a relay the test can stop
	// silently, as a phone's network does in sleep.
	h.reach["laptop-id"] = func(ctx context.Context) (net.Conn, error) {
		far, err := h.comps["laptop-id"].bring(ctx)
		if err != nil {
			return nil, err
		}
		near, page := net.Pipe()
		quiet := make(chan struct{})
		go func() { _, _ = io.Copy(far, near) }()
		go func() {
			b := make([]byte, 32<<10)
			for {
				n, err := far.Read(b)
				select {
				case <-quiet:
					// Asleep: dropped, and never closed.
					continue
				default:
				}
				if err != nil {
					_ = near.Close()
					return
				}
				if _, err := near.Write(b[:n]); err != nil {
					return
				}
			}
		}()
		cut = func() { close(quiet) }
		h.reach["laptop-id"] = nil
		return page, nil
	}
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key, Asleep: 300 * time.Millisecond})
	v := p.awaitKinds(map[string]Kind{"laptop-id": Open})
	first, _ := of(v, "laptop-id")
	p.Sight(false)
	cut()
	start := time.Now()
	p.Sight(true)
	p.await(func(v View) string {
		c, _ := of(v, "laptop-id")
		if c.State.Kind != Open || c.Window == first.Window {
			return "waiting for a new connection"
		}
		return ""
	})
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the new connection took %v", took)
	}
}

// The hub stops answering, as when it ran on a computer that stopped: the
// connections it carried may have gone with it, with nothing said. Each is
// tried, and one that doesn't answer is taken for lost, not kept open until
// the network says so.
func TestAConnectionIsTriedAsTheHubStopsAnswering(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	var cut func()
	h.reach["laptop-id"] = func(ctx context.Context) (net.Conn, error) {
		far, err := h.comps["laptop-id"].bring(ctx)
		if err != nil {
			return nil, err
		}
		near, page := net.Pipe()
		quiet := make(chan struct{})
		go func() { _, _ = io.Copy(far, near) }()
		go func() {
			b := make([]byte, 32<<10)
			for {
				n, err := far.Read(b)
				select {
				case <-quiet:
					// Gone with the hub: dropped, and never closed.
					continue
				default:
				}
				if err != nil {
					_ = near.Close()
					return
				}
				if _, err := near.Write(b[:n]); err != nil {
					return
				}
			}
		}()
		cut = func() { close(quiet) }
		h.reach["laptop-id"] = nil
		return page, nil
	}
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key, Asleep: 300 * time.Millisecond, Poll: 200 * time.Millisecond})
	v := p.awaitKinds(map[string]Kind{"laptop-id": Open})
	first, _ := of(v, "laptop-id")
	cut()
	h.mu.Lock()
	h.listErr = errors.New("the hub didn't answer")
	h.mu.Unlock()
	start := time.Now()
	p.await(func(v View) string {
		if c, _ := of(v, "laptop-id"); c.Window == first.Window {
			return "the connection is still taken for open"
		}
		return ""
	})
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the connection was taken for lost after %v", took)
	}
}

// Out of sight, the page says it shows nothing, so the terminal gets the
// computer's size back at once; back in sight, it shows what it did.
func TestOutOfSightTheTerminalGetsItsSizeBack(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key})
	v := p.awaitKinds(map[string]Kind{"laptop-id": Open})
	c, _ := of(v, "laptop-id")
	sess, err := c.Window.Attach(c.Opens[0], 40, 60)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	p.Showing("laptop-id", []string{"p1"})
	laptop.awaitSize(t, "p1 40x60")
	p.Sight(false)
	laptop.awaitSize(t, "p1 0x0")
	p.Sight(true)
	laptop.awaitSize(t, "p1 40x60")
}

// Each reason the hub closes a stream with is a state of its own. A computer
// that doesn't let the phone in isn't tried again by itself, and one that is
// busy or behind is, waiting longer each time.
func TestTheHubsReasonsAreStates(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	want := map[string]Kind{}
	var ids []string
	for reason, k := range map[string]Kind{
		ClosedOffline: Offline, ClosedOld: Old, ClosedNotAllowed: NotAllowed, ClosedBehind: Behind,
		ClosedEverythingOff: EverythingOff, ClosedBusy: Busy, "a-newer-hubs-word": NotAllowed,
	} {
		id := reason + "-id"
		h.close[id] = reason
		want[id] = k
		ids = append(ids, id)
	}
	h.set(nil, ids...)
	p := openPage(t, h, Config{Key: key})
	p.awaitKinds(want)
	// Counted over two seconds from here, however long reaching them took:
	// with waits of 50 ms doubling up to 400, that is from 1 to 10 tries.
	_, before := h.counts()
	time.Sleep(2 * time.Second)
	_, reached := h.counts()
	for _, id := range []string{"not-allowed-id", "old-id", "a-newer-hubs-word-id"} {
		if reached[id] != 1 {
			t.Errorf("%s was tried %d times by itself", id, reached[id])
		}
	}
	// offline-id is offline as the hub closes its stream, while its list
	// says online: it waits between tries too.
	for _, id := range []string{"busy-id", "behind-id", "everything-off-id", "offline-id"} {
		if n := reached[id] - before[id]; n < 1 || n > 10 {
			t.Errorf("%s was tried %d times in two seconds", id, n)
		}
	}
	// Into sight again, the one that refused is tried once more.
	p.Sight(false)
	p.Sight(true)
	p.await(func(View) string {
		if _, reached := h.counts(); reached["not-allowed-id"] != 2 {
			return "waiting for the refused computer to be tried once more"
		}
		return ""
	})
	if !strings.Contains(p.logs.all(), "doesn't let this phone in") {
		t.Errorf("the refusal isn't logged:\n%s", p.logs.all())
	}
}

// A computer of another version, one that sends what isn't serve, and one
// that says nothing at all each fail alone: the page reaches the others at
// once, and goes on.
func TestAComputerThatFailsFailsAlone(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	h.reach["old-id"] = oldKakel(t)
	h.reach["rubbish-id"] = tcpFake(t, func(c net.Conn) {
		_, _ = c.Write([]byte("HTTP/1.1 200 OK\r\n\r\nnot what was asked for\r\n"))
		_, _ = io.Copy(io.Discard, c)
	})
	h.reach["silent-id"] = tcpFake(t, func(c net.Conn) { _, _ = io.Copy(io.Discard, c) })
	h.set(nil, "old-id", "rubbish-id", "silent-id", "laptop-id")
	start := time.Now()
	p := openPage(t, h, Config{Key: key, Patience: 5 * time.Second})
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the laptop took %v, behind the others", took)
	}
	v := p.awaitKinds(map[string]Kind{"old-id": OtherVersion, "laptop-id": Open})
	if c, _ := of(v, "old-id"); c.State.Theirs.Protocol != 1 {
		t.Errorf("the old kakel says %+v", c.State.Theirs)
	}
	// Each of the others fails at its patience's end, and is tried again.
	p.await(func(View) string {
		for _, id := range []string{"rubbish-id", "silent-id"} {
			if !strings.Contains(p.logs.all(), "computer "+id+"… lost") {
				return "waiting for " + id + " to be lost"
			}
		}
		return ""
	})
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	if _, reached := h.counts(); reached["laptop-id"] != 1 || reached["old-id"] != 1 {
		t.Errorf("reached %v", reached)
	}
}

// oldKakel is a kakel that speaks serve 1, which lets anyone in.
func oldKakel(t *testing.T) func(context.Context) (net.Conn, error) {
	host := browserKey(t)
	return tcpFake(t, func(b net.Conn) {
		cfg := &ssh.ServerConfig{ServerVersion: "SSH-2.0-kakelserve_1 v0.9.0",
			PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
		cfg.AddHostKey(host)
		conn, chans, reqs, err := ssh.NewServerConn(b, cfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for ch := range chans {
			_ = ch.Reject(ssh.Prohibited, "old")
		}
		_ = conn.Close()
	})
}

// tcpFake is the way to a fake computer on this machine's loopback, which
// handle answers.
func tcpFake(t *testing.T, handle func(net.Conn)) func(context.Context) (net.Conn, error) {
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
				handle(c)
			}()
		}
	}()
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", ln.Addr().String())
	}
}

// A computer that doesn't know the browser's key isn't tried again by
// itself: the browser pairs again.
func TestAKeyAComputerDoesntKnowIsUnpaired(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	newComputer(t, h, "laptop-id", "laptop", browserKey(t).PublicKey())
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key})
	p.awaitKinds(map[string]Kind{"laptop-id": Unpaired})
	time.Sleep(500 * time.Millisecond)
	if _, reached := h.counts(); reached["laptop-id"] != 1 {
		t.Fatalf("unpaired, it was tried %d times", reached["laptop-id"])
	}
}

// With more computers than the phone may hold connections to, those past
// the limit rest, and the one the page shows is opened in place of another.
func TestPastTheLimitComputersRest(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	for _, id := range []string{"a", "b", "c"} {
		newComputer(t, h, id, id, key.PublicKey())
	}
	h.set(nil, "a", "b", "c")
	p := openPage(t, h, Config{Key: key, Most: 2})
	p.awaitKinds(map[string]Kind{"a": Open, "b": Open, "c": Resting})
	p.Want("a")
	p.Want("c")
	v := p.awaitKinds(map[string]Kind{"c": Open, "a": Open, "b": Resting})
	open := 0
	for _, c := range v.Computers {
		if c.Window != nil {
			open++
		}
	}
	if open != 2 {
		t.Fatalf("%d are connected", open)
	}
}

// The hub that doesn't answer is said so, and asked again soon; as it
// answers again, each computer is tried at once.
func TestTheHubAway(t *testing.T) {
	h := newHub(t)
	key := browserKey(t)
	laptop := newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key, Longest: 5 * time.Second})
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	h.mu.Lock()
	h.listErr = &HubStatusError{Status: 502}
	h.mu.Unlock()
	laptop.stop()
	p.await(func(v View) string {
		if v.Hub.Answered || v.Hub.Err == nil {
			return "waiting for the hub to be away"
		}
		return ""
	})
	// Long enough for the laptop's tries to wait seconds.
	time.Sleep(1500 * time.Millisecond)
	laptop.start()
	h.mu.Lock()
	h.listErr = nil
	h.mu.Unlock()
	start := time.Now()
	p.awaitKinds(map[string]Kind{"laptop-id": Open})
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("the laptop was reached %v after the hub answered", took)
	}
}

// What the browser keeps: its key, made once, and the names. Where it keeps
// nothing, the page works on with a key of its own until it closes.
func TestTheBrowsersKey(t *testing.T) {
	s := newMemStore()
	k1, kept, err := Key(s, "10.98.100.1")
	if err != nil || !kept {
		t.Fatalf("made: kept %v, %v", kept, err)
	}
	k2, kept, err := Key(s, "10.98.100.1")
	if err != nil || !kept || string(k1.PublicKey().Marshal()) != string(k2.PublicKey().Marshal()) {
		t.Fatalf("again: kept %v, %v, and the same key: %v", kept, err, string(k1.PublicKey().Marshal()) == string(k2.PublicKey().Marshal()))
	}
	other, _, _ := Key(s, "10.98.100.2")
	if string(other.PublicKey().Marshal()) == string(k1.PublicKey().Marshal()) {
		t.Error("another hub's page has the same key")
	}
	for _, s := range []Store{NoStore{}, &memStore{kept: map[string]string{}, refuse: true}} {
		k, kept, err := Key(s, "10.98.100.1")
		if err != nil || kept || k == nil {
			t.Errorf("%T: %v, kept %v, %v", s, k, kept, err)
		}
	}
	// Rubbish kept is replaced.
	bad := newMemStore()
	bad.kept[keyAt("10.98.100.1")] = `{"seed":"bm90IGEga2V5"}`
	if _, kept, err := Key(bad, "10.98.100.1"); err != nil || !kept || strings.Contains(bad.kept[keyAt("10.98.100.1")], "bm90IGEga2V5") {
		t.Errorf("over rubbish: kept %v, %v", kept, err)
	}
}

// With storage refused, the page reaches its computers all the same, and
// says the key isn't kept, which the log says too.
func TestStorageRefused(t *testing.T) {
	h := newHub(t)
	store := &memStore{kept: map[string]string{}, refuse: true}
	key, kept, err := Key(store, "10.98.100.1")
	if err != nil || kept {
		t.Fatal(kept, err)
	}
	newComputer(t, h, "laptop-id", "laptop", key.PublicKey())
	h.set(nil, "laptop-id")
	p := openPage(t, h, Config{Key: key, Store: store})
	v := p.await(func(v View) string {
		if c, _ := of(v, "laptop-id"); c.State.Kind != Open || c.Name != "laptop" {
			return "waiting for the laptop"
		}
		return ""
	})
	if !v.KeyKept {
		// Given in Config: kept is the page's to say.
		t.Log("a key given is taken for kept")
	}
	if !strings.Contains(p.logs.all(), "names can't be kept") {
		t.Errorf("the names not kept aren't logged:\n%s", p.logs.all())
	}

	made := openPage(t, h, Config{Store: NoStore{}})
	if made.View().KeyKept {
		t.Error("with nothing kept, the key is said to be kept")
	}
	if !strings.Contains(made.logs.all(), "keeps nothing") {
		t.Errorf("not logged:\n%s", made.logs.all())
	}
}

// Names kept are taken only as they can be, and those of computers off the
// list go.
func TestNamesKept(t *testing.T) {
	s := newMemStore()
	s.kept[namesAt("hub")] = `{"a":"laptop","":"none","b":""}`
	n := loadNames(s, "hub")
	if n.of("a") != "laptop" || n.of("b") != "" || n.of("") != "" {
		t.Fatalf("read %v", n.all)
	}
	if err := n.set("c", "nas", []string{"c"}); err != nil {
		t.Fatal(err)
	}
	var back map[string]string
	if err := json.Unmarshal([]byte(s.kept[namesAt("hub")]), &back); err != nil || len(back) != 1 || back["c"] != "nas" {
		t.Fatalf("kept %v: %v", back, err)
	}
	s.kept[namesAt("hub")] = "not json"
	if n := loadNames(s, "hub"); len(n.all) != 0 {
		t.Fatalf("from rubbish: %v", n.all)
	}
}

// The hub's list is read as the hub writes it, with what can't be taken
// left out.
func TestTheHubsList(t *testing.T) {
	got, err := parseList(strings.NewReader(`{"computers":[{"id":"a","online":true,"seen":1700000000000,"page":true},
		{"id":"b","online":false,"seen":0,"page":false},{"id":"","online":true},{"id":"a","online":false}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].Online || !got[0].Page || !got[0].Seen.Equal(time.UnixMilli(1700000000000)) || got[1].Online || !got[1].Seen.IsZero() {
		t.Fatalf("read %+v", got)
	}
	if _, err := parseList(strings.NewReader("<html>")); err == nil {
		t.Fatal("rubbish was read")
	}
}

// After a restart under another run, a terminal is found by window and
// title alone where one has them: two of the same title are left to the
// page.
func TestTheTerminalFoundAgain(t *testing.T) {
	k := &keptTerm{run: "r1", id: "p1", phone: "phone-pixel", host: "Local", label: "~"}
	opens := []serve.Open{{ID: "x", Host: "Local", Label: "~"}, {ID: "y", Host: "Local", Label: "~", Phone: "phone-pixel"}}
	if o, ok := k.in("r2", opens); !ok || o.ID != "y" {
		t.Fatalf("found %+v, %v", o, ok)
	}
	if _, ok := k.in("r1", opens); ok {
		t.Fatal("in the same run, another ID was taken for it")
	}
	two := append(opens, serve.Open{ID: "z", Host: "Local", Label: "~", Phone: "phone-pixel"})
	if o, ok := k.in("r2", two); ok {
		t.Fatalf("of two, %+v was taken", o)
	}
}

// The states have the seconds a wait has left, rounded up.
func TestTheWaitsSeconds(t *testing.T) {
	now := time.Now()
	if s := (State{Kind: Wait, Until: now.Add(1500 * time.Millisecond)}).Seconds(now); s != 2 {
		t.Fatalf("%d seconds", s)
	}
	if s := (State{Kind: Lost, Until: now.Add(time.Second)}).Seconds(now); s != 0 {
		t.Fatalf("%d seconds of a Lost", s)
	}
}

// The words the hub closes a stream with are the hub's own.
func TestClosedErrorSaysNoSecret(t *testing.T) {
	err := &ClosedError{Reason: ClosedBusy}
	var c *ClosedError
	if !errors.As(error(err), &c) || !strings.Contains(err.Error(), "busy") {
		t.Fatal(err)
	}
}
