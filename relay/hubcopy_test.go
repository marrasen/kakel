//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// A hub recovering shows the recovery code's key, takes copies on one door,
// and gives nobody anything, not even one of the network.
func TestAHubRecovers(t *testing.T) {
	n := newRunHub(t)
	var mu sync.Mutex
	var parts []HubCopy
	var from []ed25519.PublicKey
	have := false
	_, at := gathers(t, n, Gathering{Key: n.code.AdminKey(), Copy: func(_ context.Context, key ed25519.PublicKey, p HubCopy) (HubCopyTook, error) {
		mu.Lock()
		defer mu.Unlock()
		if key.Equal(n.server.key.Public()) {
			return HubCopyTook{}, errors.New("that copy isn't this network's")
		}
		parts, from = append(parts, p), append(from, key)
		return HubCopyTook{Have: have}, nil
	}})
	// came is what came so far.
	came := func() ([]HubCopy, []ed25519.PublicKey) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(parts), slices.Clone(from)
	}
	h := shown(t, at, n.door)
	if !n.r1.IsRecoveryKey(h.Key) {
		t.Fatal("recovering, the hub doesn't show the recovery key")
	}
	stranger := newNetMember(t, network.RoleAdmin)
	for who, key := range map[string]ed25519.PrivateKey{"a laptop": n.laptop.key, "a stranger": stranger.key} {
		c := h.Client(key, n.door)
		defer c.Close()
		for what, try := range map[string]func() error{
			"roster":  func() error { _, err := c.Rosters(ctx(t), 0); return err },
			"records": func() error { _, err := c.Records(ctx(t), 0); return err },
			"keys":    func() error { _, err := c.Keys(ctx(t)); return err },
			"swap":    func() error { return c.SwapRosters(ctx(t), []network.SignedRoster{n.v1}) },
			"push": func() error {
				_, err := c.PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1}})
				return err
			},
			"control": func() error { ctl, err := c.Control(ctx(t)); closeCtl(ctl); return err },
			"move":    func() error { _, err := c.HandedHub(ctx(t)); return err },
		} {
			if try() == nil {
				t.Errorf("recovering, the hub opened its door %s to %s", what, who)
			}
		}
	}

	whole := network.Copy{Rosters: []network.SignedRoster{n.v1}, Vouch: network.RecoveryVouch{Version: 1, Sig: []byte("v")},
		Keys: map[uint64][]byte{1: []byte("k")}}
	for i := range 5 {
		whole.Records = append(whole.Records, network.Sealed{ID: fmt.Sprintf("%032x", i), Box: bytes.Repeat([]byte{byte(i)}, copyPart/2), Sig: []byte{byte(i)}})
	}
	desktop := h.Client(n.desktop.key, n.door)
	defer desktop.Close()
	if err := desktop.HandCopy(ctx(t), whole); err != nil {
		t.Fatal(err)
	}
	var got network.Copy
	handed, by := came()
	for i, p := range handed {
		if !bytes.Equal(p.Sum, whole.Sum()) || p.Last != (i == len(handed)-1) || !by[i].Equal(n.desktop.key.Public()) {
			t.Errorf("part %d of %d: last %v", i, len(handed), p.Last)
		}
		got.Rosters, got.Records = append(got.Rosters, p.Rosters...), append(got.Records, p.Records...)
	}
	// The roster alone comes first, and then the rest.
	if len(handed) != 4 || len(got.Rosters) != 1 || len(got.Records) != 5 {
		t.Fatalf("%d parts, with %d versions and %d records", len(handed), len(got.Rosters), len(got.Records))
	}
	mu.Lock()
	parts, have = nil, true
	mu.Unlock()
	err := desktop.HandCopy(ctx(t), whole)
	if handed, _ = came(); err != nil || len(handed) != 1 {
		t.Errorf("what the hub had already came again, in %d parts: %v", len(handed), err)
	}
	server := h.Client(n.server.key, n.door)
	defer server.Close()
	var ref *NetRefusedError
	if err := server.HandCopy(ctx(t), whole); !errors.As(err, &ref) {
		t.Errorf("one refused: %v", err)
	}
	err = desktop.SayReplaced(ctx(t), n.v1)
	if handed, _ = came(); err != nil || !handed[len(handed)-1].Replaced || len(handed[len(handed)-1].Rosters) != 1 {
		t.Errorf("a replaced sheet isn't told with its proof: %v", err)
	}
}

// Whatever a copy has in it, each part is one that the door takes, the first
// has roster versions alone, and nothing is lost on the way.
func TestACopyGoesInPartsThatTheDoorTakes(t *testing.T) {
	n := newRunHub(t)
	whole := network.Copy{Keys: map[uint64][]byte{}, Heard: map[uint64]int64{}}
	last, sr := n.r1, n.v1
	whole.Rosters = append(whole.Rosters, sr)
	for range 6 {
		sr, last = n.next(last, n.admin, func(*network.Roster) {})
		whole.Rosters = append(whole.Rosters, sr)
	}
	whole.Vouch = network.RecoveryVouch{Version: 4, Sig: []byte("v")}
	for i := range uint64(1500) {
		whole.Keys[i], whole.Heard[i] = bytes.Repeat([]byte("k"), 100), int64(i)
	}
	for i := range 2500 {
		whole.Records = append(whole.Records, network.Sealed{ID: fmt.Sprintf("%032x", i)})
	}
	for range 7 {
		whole.Records = append(whole.Records, network.Sealed{Box: make([]byte, 256<<10)})
	}
	for i := range 700 {
		whole.Heads = append(whole.Heads, network.SignedHead{Sig: []byte{byte(i)}})
	}
	parts := CopyInParts(whole)
	var got network.Copy
	got.Keys, got.Heard = map[uint64][]byte{}, map[uint64]int64{}
	var earlier []network.SignedRoster
	for i, p := range parts {
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if most := mostFirstCopy; len(b) > most {
			t.Errorf("part %d has %d bytes, more than %d", i, len(b), most)
		}
		var back HubCopy
		if err := network.UnmarshalCopy(b, &back, copyParts); err != nil {
			t.Errorf("part %d isn't taken: %v", i, err)
		}
		if len(back.Rosters) > 0 && len(back.Earlier)+len(back.Keys)+len(back.Heads)+len(back.Records) > 0 {
			t.Errorf("part %d has more in it than who its kakel is", i)
		}
		if back.Last != (i == len(parts)-1) {
			t.Errorf("part %d of %d: last %v", i, len(parts), back.Last)
		}
		got.Rosters, earlier = append(got.Rosters, back.Rosters...), append(earlier, back.Earlier...)
		got.Heads, got.Records = append(got.Heads, back.Heads...), append(got.Records, back.Records...)
		maps.Copy(got.Keys, back.Keys)
		maps.Copy(got.Heard, back.Heard)
	}
	slices.Reverse(earlier)
	if len(earlier) != 3 {
		t.Errorf("%d versions before the vouched one", len(earlier))
	}
	got.Rosters = append(earlier, got.Rosters...)
	if !bytes.Equal(got.Sum(), whole.Sum()) || len(got.Heard) != 1500 {
		t.Error("something was lost on the way")
	}
}

// Somebody with the door key alone sends as much as the door takes, made to take
// the most memory. Nothing is made of it before it is counted.
func TestAStrangersPartTakesLittleMemory(t *testing.T) {
	for name, fill := range map[string][]byte{
		"the most that the door takes": bytes.Repeat([]byte(",{}"), mostFirstCopy/3-20),
		"four times that":              bytes.Repeat([]byte(",{}"), mostFirstCopy),
	} {
		body := append(append([]byte(`{"records":[{}`), fill...), `]}`...)
		called := false
		g := &gathering{Gathering: Gathering{Copy: func(context.Context, ed25519.PublicKey, HubCopy) (HubCopyTook, error) {
			called = true
			return HubCopyTook{}, nil
		}}}
		var was, is runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&was)
		w := httptest.NewRecorder()
		(&NetworkServer{}).serveCopy(w, httptest.NewRequest(http.MethodPost, "/"+netCopy, bytes.NewReader(body)), g, caller{stranger: true})
		runtime.ReadMemStats(&is)
		if called || w.Code < 400 {
			t.Errorf("%s: taken", name)
		}
		if took := is.TotalAlloc - was.TotalAlloc; took > 16<<20 {
			t.Errorf("%s: %d MiB of memory for %d KiB", name, took>>20, len(body)>>10)
		}
	}
}

// Strangers with the door key start parts that never end, more than there are
// places: a kakel of the network hands its copy over all the same.
func TestSlowStrangersKeepNobodyOut(t *testing.T) {
	n := newRunHub(t)
	_, at := gathers(t, n, Gathering{Key: n.code.AdminKey(), Copy: func(_ context.Context, key ed25519.PublicKey, _ HubCopy) (HubCopyTook, error) {
		if !key.Equal(n.desktop.key.Public()) {
			return HubCopyTook{}, errors.New("a stranger")
		}
		return HubCopyTook{}, nil
	}})
	h := shown(t, at, n.door)
	var wg sync.WaitGroup
	defer wg.Wait()
	began := make(chan struct{}, 2*mostFirstCopies)
	for range 2 * mostFirstCopies {
		c := h.Client(newNetMember(t, network.RoleAdmin).key, n.door)
		defer c.Close()
		if err := c.setup(); err != nil {
			t.Fatal(err)
		}
		r, w := io.Pipe()
		defer w.Close()
		wg.Go(func() {
			_, _ = w.Write([]byte(`{"records":[`))
			began <- struct{}{}
		})
		wg.Go(func() {
			req, err := http.NewRequestWithContext(ctx(t), http.MethodPost, c.to(netCopy), r)
			if err != nil {
				return
			}
			if resp, err := c.client.Do(req); err == nil {
				_ = resp.Body.Close()
			}
			_ = r.Close()
		})
	}
	for range 2 * mostFirstCopies {
		<-began
	}
	desktop := h.Client(n.desktop.key, n.door)
	defer desktop.Close()
	start := time.Now()
	whole := network.Copy{Rosters: []network.SignedRoster{n.v1}, Vouch: network.RecoveryVouch{Version: 1}, Records: make([]network.Sealed, 3000)}
	if err := desktop.HandCopy(ctx(t), whole); err != nil {
		t.Errorf("a kakel of the network is kept out: %v", err)
	}
	if d := time.Since(start); d > firstCopyWithin/2 {
		t.Errorf("it took %v", d)
	}
}

// A part that doesn't come ends in time, and gives its place back.
func TestAPartOfACopyHasToCome(t *testing.T) {
	var c copying
	ctl := http.NewResponseController(httptest.NewRecorder())
	var first *copyRead
	for i := range mostFirstCopies {
		rd, most := c.start(fmt.Sprint(i), ctl)
		if rd == nil || most != mostFirstCopy {
			t.Fatalf("stranger %d has no place", i)
		}
		if i == 0 {
			first = rd
		}
	}
	if rd, _ := c.start("one more", ctl); rd == nil || slices.Contains(c.reads, first) || len(c.reads) != mostFirstCopies {
		t.Error("the oldest doesn't give way")
	}
	// Another of the same key takes the place of the one before.
	if rd, _ := c.start("one more", ctl); rd == nil || len(c.reads) != mostFirstCopies {
		t.Error("one key has two places")
	}
	for i := range mostCopying {
		c.took(fmt.Sprint("known", i))
		if rd, most := c.start(fmt.Sprint("known", i), ctl); rd == nil || most != mostCopyBody {
			t.Error("one that is known has no place of its own")
		}
	}
	c.took("late")
	if rd, _ := c.start("late", ctl); rd != nil || len(c.reads) != mostFirstCopies+mostCopying {
		t.Error("one that is known drives another out")
	}
	for range 2 * mostKnown {
		c.took(rand.Text())
	}
	if len(c.known) > mostKnown {
		t.Errorf("%d keys are remembered", len(c.known))
	}
}
