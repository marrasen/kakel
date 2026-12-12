package network

import (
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
	if _, err := s.UseInvite("../x", timeZero); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a path as an invite ID: %v", err)
	}
}
