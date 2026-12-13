package network

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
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
		parent, fork, err := s.RecoveryFork(c.sr)
		if err != nil || fork != c.fork || (fork && parent != c.parent) {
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
