package network

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestTheStoreKeepsItsCopyAcrossOpens(t *testing.T) {
	n := newNet(t)
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	key, keys := n.key, Keyring{1: n.key}
	id := NewID()
	r1 := write(t, n, n.laptop, machine(id, 1, `{"v":1}`), 1, key)
	r2 := write(t, n, n.laptop, machine(id, 2, `{"v":2}`), 1, key)
	if err := s.PutRecord(r1); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRecord(r2); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRecord(r1); !errors.Is(err, ErrOlder) {
		t.Fatalf("an older revision over a newer: %v", err)
	}
	other := write(t, n, n.desktop, machine(NewID(), 1, `{}`), 1, key)
	if err := s.PutRecord(other); err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	v2, _ := next(t, n.r1, n.adminA, nil)
	if err := s.PutRoster(v2); err != nil {
		t.Fatal(err)
	}
	w, _ := WrapDataKey(n.r1, n.key, n.laptop.dev.BoxKey)
	if err := s.PutWrappedKey(n.r1, w, n.laptop.box); err != nil {
		t.Fatal(err)
	}
	if err := s.PutWrappedKey(n.r1, w, n.laptop.box); err != nil {
		t.Fatalf("the same key again: %v", err)
	}
	if err := s.PutWrappedKey(n.r1, append([]byte{1}, w...), n.laptop.box); err == nil {
		t.Fatal("a broken key was kept")
	}
	sh, _ := SignHead(n.r1.Network, Head{Writer: n.laptop.dev.ID, Seq: 2, Revisions: map[string]uint64{id: 2}}, n.laptop.key)
	if err := s.PutHead(sh); err != nil {
		t.Fatal(err)
	}
	sh1, _ := SignHead(n.r1.Network, Head{Writer: n.laptop.dev.ID, Seq: 1}, n.laptop.key)
	if err := s.PutHead(sh1); !errors.Is(err, ErrHeadOld) {
		t.Fatalf("an older head: %v", err)
	}
	if err := s.Queue(r2); err != nil {
		t.Fatal(err)
	}
	if err := s.Queue(other); err != nil {
		t.Fatal(err)
	}

	// A newfile copy left half way is not read as a record.
	if err := os.WriteFile(filepath.Join(dir, dirRecords, "."+id+"~99.json-123"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err = OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Record(id)
	if err != nil || !ok || got.Revision != 2 {
		t.Fatalf("record after reopening: %v %v %+v", ok, err, got)
	}
	rec, err := OpenRecord(n.r1, keys, nil, got)
	if err != nil || string(rec.Body) != `{"v":2}` {
		t.Fatalf("open the stored record: %v", err)
	}
	all, err := s.Records()
	if err != nil || len(all) != 2 {
		t.Fatalf("records: %d %v", len(all), err)
	}
	files, _ := os.ReadDir(filepath.Join(dir, dirRecords))
	var copies int
	for _, f := range files {
		if strings.HasPrefix(f.Name(), id) {
			copies++
		}
	}
	if copies != 1 {
		t.Fatalf("%d copies of one record on disk", copies)
	}
	chain, err := s.Rosters(1)
	if err != nil || len(chain) != 1 {
		t.Fatalf("rosters after 1: %d %v", len(chain), err)
	}
	if _, err := Advance(n.r1, chain); err != nil {
		t.Fatal(err)
	}
	wk, err := s.WrappedKeys()
	if err != nil || len(wk[1]) == 0 {
		t.Fatalf("wrapped keys: %v", err)
	}
	if k, err := UnwrapDataKey(n.r1, wk[1], n.laptop.box); err != nil || k != key {
		t.Fatalf("unwrap the stored key: %v", err)
	}
	if kr, err := s.Keyring(n.laptop.box); err != nil || len(kr) != 1 || kr[1] != key {
		t.Fatalf("the keyring: %v %v", kr, err)
	}
	heads, err := s.Heads()
	if err != nil || len(heads) != 1 {
		t.Fatalf("heads: %d %v", len(heads), err)
	}
	if h, err := OpenHead(n.r1, heads[0]); err != nil || h.Seq != 2 {
		t.Fatalf("stored head: %v", err)
	}

	// The outbox keeps its order, and loses what was sent.
	out, err := s.Outbox()
	if err != nil || len(out) != 2 || out[0].ID != id || out[1].ID != other.ID {
		t.Fatalf("outbox: %v %+v", err, out)
	}
	if err := s.Sent(r2); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.Outbox(); len(out) != 1 || out[0].ID != other.ID {
		t.Fatalf("outbox after sending: %+v", out)
	}
	// A new write after reopening does not take a name in use.
	if err := s.Queue(r1); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.Outbox(); len(out) != 2 || out[1].ID != id {
		t.Fatalf("outbox after one more: %+v", out)
	}
}

func TestTheStoreRefusesIDsThatAreNotIDs(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutRecord(Sealed{ID: "../../evil"}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a path as an ID: %v", err)
	}
	if _, _, err := s.Record("../x"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a path as an ID: %v", err)
	}
	if _, err := s.Invite("../x", timeZero); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a path as an invite ID: %v", err)
	}
}

// A kakel that joined at version 3 fills in the versions before from a
// relay, each the one the next names, and nothing else.
func TestTheStoreFillsInEarlierVersions(t *testing.T) {
	n := newNet(t)
	v2, r2 := next(t, n.r1, n.adminA, nil)
	v3, r3 := next(t, r2, n.adminA, nil)
	other, _ := next(t, n.r1, n.adminB, func(r *Roster) { r.Relays = nil })
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(v3, r3); err != nil {
		t.Fatal(err)
	}
	if err := s.PutEarlier(n.v1); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("a version two before: %v", err)
	}
	if err := s.PutEarlier(other); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("a version 2 the chain does not name: %v", err)
	}
	if err := s.PutEarlier(v2); err != nil {
		t.Fatal(err)
	}
	if err := s.PutEarlier(n.v1); err != nil {
		t.Fatal(err)
	}
	if err := s.PutEarlier(n.v1); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("version 1 again: %v", err)
	}
	all, err := s.Rosters(0)
	if err != nil || len(all) != 3 {
		t.Fatalf("holds %d versions, %v", len(all), err)
	}
	if r, _, err := s.Roster(); err != nil || r.Version != 3 {
		t.Fatalf("newest %v, %v", r, err)
	}
	if v, err := v2.Version(); err != nil || v != 2 {
		t.Fatalf("Version = %d, %v", v, err)
	}
}

// RecoveryFork tells a version at a height held that the recovery key
// signed from one an admin signed, and from the versions held.
func TestTheStoreTellsARecoveryFork(t *testing.T) {
	n := newNet(t)
	v2, r2 := next(t, n.r1, n.adminA, nil)
	v3, _ := next(t, r2, n.adminA, nil)
	byCode, _ := next(t, n.r1, n.code.AdminKey(), func(r *Roster) { r.Relays = nil })
	byAdmin, _ := next(t, n.r1, n.adminB, func(r *Roster) { r.Relays = nil })
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoster(v2); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what   string
		sr     SignedRoster
		fork   bool
		parent uint64
	}{
		{"the version held", v2, false, 0},
		{"the next version", v3, false, 0},
		{"one the code signed", byCode, true, 1},
		{"one an admin signed", byAdmin, false, 1},
	} {
		parent, run, err := s.RecoveryFork(c.sr)
		if fork := len(run) > 0; err != nil || fork != c.fork || (fork && parent != c.parent) {
			t.Errorf("%s: %d, %v, %v", c.what, parent, fork, err)
		}
	}
}

// Each relay in the roster gets every edit: one stays in the outbox
// until every relay took it, a relay is not sent what it took, and a
// relay off the roster is waited for no more.
func TestTheOutboxWaitsForEveryRelay(t *testing.T) {
	n := newNet(t)
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := n.r1.Relays[0].Address
	pin := sha256.Sum256([]byte("picard cert"))
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	v2, r2 := next(t, n.r1, n.adminA, func(r *Roster) {
		r.Relays = append(r.Relays, Relay{Address: "picard.example:7443", Pin: pin[:]})
	})
	if err := s.PutRoster(v2); err != nil {
		t.Fatal(err)
	}
	id := NewID()
	e1 := write(t, n, n.laptop, machine(id, 1, `{"v":1}`), 1, n.key)
	e2 := write(t, n, n.laptop, machine(id, 2, `{"v":2}`), 1, n.key)
	for _, e := range []Sealed{e1, e2} {
		if err := s.Queue(e); err != nil {
			t.Fatal(err)
		}
	}
	waits := func(addr string) int {
		out, err := s.OutboxFor(addr)
		if err != nil {
			t.Fatal(err)
		}
		return len(out)
	}
	// Picard took the first edit: the second waits for it, both for home.
	if err := s.SentTo("picard.example:7443", e1); err != nil {
		t.Fatal(err)
	}
	if h, p := waits(home), waits("picard.example:7443"); h != 2 || p != 1 {
		t.Fatalf("waiting for home %d, for picard %d: want 2 and 1", h, p)
	}
	// Home took both: picard still lacks the second.
	if err := s.SentTo(home, e2); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.Outbox(); len(out) != 1 || out[0].Revision != 2 {
		t.Fatalf("the outbox holds %d edits, want the second alone", len(out))
	}
	// Opened again, it knows what each relay took.
	s, err = OpenStore(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if h, p := waits(home), waits("picard.example:7443"); h != 0 || p != 1 {
		t.Fatalf("opened again, waiting for home %d, for picard %d: want 0 and 1", h, p)
	}
	// Picard off the roster: nothing waits for it any more.
	v3, _ := next(t, r2, n.adminA, func(r *Roster) { r.Relays = r.Relays[:1] })
	if err := s.PutRoster(v3); err != nil {
		t.Fatal(err)
	}
	if err := s.Tidy(); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.Outbox(); len(out) != 0 {
		t.Fatalf("%d edits wait for a relay off the roster", len(out))
	}
	if names, _ := s.names(dirOutSent); len(names) != 0 {
		t.Fatalf("what the relays took is still kept: %v", names)
	}
}

// chainOf puts versions versions of n's roster in s, and is the last.
func chainOf(t testing.TB, n *nw, s *Store, versions int) *Roster {
	t.Helper()
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	cur := n.r1
	for range versions - 1 {
		sr, r := next(t, cur, n.adminA, nil)
		if err := s.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
		cur = r
	}
	return cur
}

// Reading the newest roster costs the same however many versions are held,
// as each connection of a phone reads it more than once.
func TestTheNewestRosterCostsTheSameWhateverTheHistory(t *testing.T) {
	cost := func(versions int) float64 {
		s, err := OpenStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		chainOf(t, newNet(t), s, versions)
		if _, _, err := s.Roster(); err != nil {
			t.Fatal(err)
		}
		return testing.AllocsPerRun(20, func() {
			if r, _, err := s.Roster(); err != nil || r.Version != uint64(versions) {
				t.Fatalf("%v, %v", r, err)
			}
		})
	}
	few, many := cost(7), cost(100)
	t.Logf("7 versions: %.0f allocations; 100: %.0f", few, many)
	if many > 1.2*few {
		t.Errorf("at 100 versions the newest takes %.0f allocations, at 7 %.0f", many, few)
	}
}

// A version more costs the same however many are held: it is checked against
// the newest, and none of the others is read again.
func TestAVersionMoreReadsNoOther(t *testing.T) {
	n := newNet(t)
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	var signed []SignedRoster
	for r := n.r1; len(signed) < 4; {
		sr, after := next(t, r, n.adminA, nil)
		signed, r = append(signed, sr), after
	}
	for _, sr := range signed[:3] {
		if err := s.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Roster(); err != nil {
		t.Fatal(err)
	}
	// Whoever reads version 2 again now fails.
	if err := os.WriteFile(s.path(dirRoster, rosterName(2)), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, run, err := s.RecoveryFork(signed[3]); run != nil || err != nil {
		t.Errorf("asking whether the next one is a fork: %v, %v", run, err)
	}
	if err := s.PutRoster(signed[3]); err != nil {
		t.Errorf("the next one: %v", err)
	}
	if err := s.PutRoster(signed[3]); err != nil {
		t.Errorf("the newest again: %v", err)
	}
	if err := s.PutRoster(signed[1]); !errors.Is(err, ErrOlder) {
		t.Errorf("one held already: %v", err)
	}
	if err := s.PutEarlier(signed[1]); !errors.Is(err, ErrUntrusted) {
		t.Errorf("one held already, as an earlier one: %v", err)
	}
	if r, _, err := s.Roster(); err != nil || r.Version != 5 {
		t.Errorf("the newest is %+v, %v", r, err)
	}
	// Nor do those who ask for all of them at every change: what a change
	// costs doesn't grow with the versions.
	if held, rs, err := s.Chain(); err != nil || len(held) != 5 || len(rs) != 5 || rs[0].Version != 1 || rs[4].Version != 5 {
		t.Errorf("all of them: %d and %d, %v", len(held), len(rs), err)
	}
	// The damage is found by what reads them all.
	if _, err := s.Rosters(0); err == nil {
		t.Error("the damaged version isn't found")
	}
}

// The newest roster is the newest one on disk, whoever put it there and
// however lately, the one a fork left included; and it is the caller's
// own.
func TestTheNewestRosterIsNeverAnOlderOne(t *testing.T) {
	n := newNet(t)
	dir := t.TempDir()
	open := func() *Store {
		s, err := OpenStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s, writer := open(), open()
	r := chainOf(t, n, writer, 3)
	holds := func(want *Roster, what string) {
		t.Helper()
		got, sr, err := s.Roster()
		if err != nil || string(got.Hash()) != string(want.Hash()) {
			t.Fatalf("%s: holds %v, %v; want version %d", what, got, err, want.Version)
		}
		if back, err := sr.open(); err != nil || string(back.Hash()) != string(want.Hash()) {
			t.Fatalf("%s: its signed form: %v", what, err)
		}
		// Spoiling what it returned spoils nothing.
		got.Version, got.Devices[0].ID, got.Devices[0].DeviceKey[0] = 99, "x", got.Devices[0].DeviceKey[0]+1
		sr.Data[0]++
	}
	holds(r, "three versions")
	holds(r, "asked again")
	v3 := r
	for range 20 {
		sr, up := next(t, r, n.adminA, nil)
		if err := writer.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
		holds(up, "a version a moment old")
		r = up
	}
	// The code takes the network back from version 3 on.
	fork, forked := next(t, v3, n.code.AdminKey(), func(r *Roster) { r.Relays = nil })
	if err := writer.PutRoster(fork); err != nil {
		t.Fatal(err)
	}
	holds(forked, "a fork lower down")
	// And again at the height the store read last.
	sr, up := next(t, forked, n.adminA, nil)
	if err := writer.PutRoster(sr); err != nil {
		t.Fatal(err)
	}
	holds(up, "one after the fork")
	fork, again := next(t, forked, n.code.AdminKey(), func(r *Roster) { r.PhoneNames = true })
	if err := writer.PutRoster(fork); err != nil {
		t.Fatal(err)
	}
	holds(again, "a fork at the newest height")
	if hist, err := s.History(); err != nil || len(hist) != int(again.Version) || string(hist[len(hist)-1].Hash()) != string(again.Hash()) {
		t.Fatalf("the history: %d versions, %v", len(hist), err)
	}
}

// A damaged store isn't trusted: the newest version damaged shows at once,
// an older one the next time the whole chain is read, at the latest after
// wholeChainEvery, and again each time until it is mended.
func TestADamagedStoreIsFound(t *testing.T) {
	n := newNet(t)
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	newest := chainOf(t, n, s, 5)
	spoil := func(v uint64, how func(b []byte) []byte) (mend func()) {
		t.Helper()
		path := filepath.Join(dir, dirRoster, rosterName(v)+".json")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, how(append([]byte{}, b...)), 0o600); err != nil {
			t.Fatal(err)
		}
		return func() {
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	fine := func() {
		t.Helper()
		if r, _, err := s.Roster(); err != nil || r.Version != newest.Version {
			t.Fatalf("holds %v, %v", r, err)
		}
	}
	found := func(what string) {
		t.Helper()
		for range 3 {
			if r, _, err := s.Roster(); err == nil {
				t.Fatalf("%s: version %d was trusted", what, r.Version)
			}
		}
	}
	fine()
	// One byte of what is signed.
	flip := func(b []byte) []byte { b[len(b)/2] ^= 1; return b }
	mend := spoil(5, flip)
	found("the newest version damaged")
	mend()
	fine()
	mend = spoil(5, func(b []byte) []byte { return b[:len(b)/2] })
	found("the newest version cut short")
	mend()
	fine()
	mend = spoil(2, flip)
	if _, err := s.History(); err == nil {
		t.Fatal("a history with a damaged version was trusted")
	}
	found("an older version damaged, and the whole chain read")
	mend()
	fine()
	mend = spoil(2, flip)
	s.topAt = s.topAt.Add(-wholeChainEvery)
	found("an older version damaged, a minute later")
	mend()
	fine()
}

func BenchmarkRoster(b *testing.B) {
	for _, versions := range []int{7, 100} {
		b.Run(strconv.Itoa(versions), func(b *testing.B) {
			s, err := OpenStore(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			chainOf(b, newNet(b), s, versions)
			for b.Loop() {
				if _, _, err := s.Roster(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// A version in the middle of the chain swapped for another one, validly
// signed after the same version before it, is found though every version
// after it is the same file as when it was last checked: those follow the
// one that is gone.
func TestASwappedMiddleVersionIsFound(t *testing.T) {
	n := newNet(t)
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	chainOf(t, n, s, 2)
	v2, _, err := s.Roster()
	if err != nil {
		t.Fatal(err)
	}
	cur := v2
	for range 3 {
		sr, r := next(t, cur, n.adminA, nil)
		if err := s.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
		cur = r
	}
	if hist, err := s.History(); err != nil || len(hist) != 5 {
		t.Fatalf("%d versions, %v", len(hist), err)
	}
	other, _ := next(t, v2, n.adminA, func(r *Roster) { r.PhoneNames = !r.PhoneNames })
	if _, err := Verify(v2, other); err != nil {
		t.Fatalf("the other version 3 isn't valid in itself: %v", err)
	}
	if err := os.Remove(s.path(dirRoster, rosterName(3))); err != nil {
		t.Fatal(err)
	}
	if err := s.write(dirRoster, rosterName(3), other); err != nil {
		t.Fatal(err)
	}
	if hist, err := s.History(); err == nil {
		t.Fatalf("a chain of %d versions with another version 3 was trusted", len(hist))
	}
}
