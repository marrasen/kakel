package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// plainSealed is a sealed record for the store, which opens none.
func plainSealed(id string, rev uint64) Sealed {
	return Sealed{ID: id, Kind: KindMachine, Revision: rev, Epoch: 1, Nonce: bytes.Repeat([]byte{1}, 24),
		Box: bytes.Repeat([]byte{byte(rev)}, 400), Sealer: NewID(), Sig: bytes.Repeat([]byte{3}, 64)}
}

func openAt(tb testing.TB, dir string) *Store {
	tb.Helper()
	s, err := OpenStore(dir)
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

// filesIn are the names in one of the store's folders.
func filesIn(tb testing.TB, dir, d string) []string {
	tb.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, d))
	if err != nil {
		tb.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// Two programs write one store: each sees what the other wrote.
func TestAStoreSeesWhatAnotherWrote(t *testing.T) {
	dir := t.TempDir()
	a, b := openAt(t, dir), openAt(t, dir)
	id := NewID()
	soon := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(2 * folderSettles); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("not seen: " + what)
			}
		}
	}
	for rev := uint64(1); rev <= 6; rev++ {
		w, r := a, b
		if rev%2 == 0 {
			w, r = b, a
		}
		sl := plainSealed(id, rev)
		if err := w.PutRecord(sl); err != nil {
			t.Fatal(err)
		}
		if err := w.Queue(sl); err != nil {
			t.Fatal(err)
		}
		soon(fmt.Sprint("revision ", rev), func() bool {
			got, ok, err := r.Record(id)
			out, err2 := r.Outbox()
			return err == nil && err2 == nil && ok && got.Revision == rev && len(out) == int(rev)
		})
	}
	if err := a.Sent(plainSealed(id, 5)); err != nil {
		t.Fatal(err)
	}
	soon("the edits sent", func() bool { out, err := b.Outbox(); return err == nil && len(out) == 1 })
	if files := filesIn(t, dir, dirRecords); len(files) != 1 {
		t.Errorf("the records are %v", files)
	}
}

// Another process that uses a name again, with something else in it, is
// seen too.
func TestAStoreReadsANameUsedAgain(t *testing.T) {
	dir := t.TempDir()
	s := openAt(t, dir)
	id := NewID()
	if err := s.PutRecord(plainSealed(id, 1)); err != nil {
		t.Fatal(err)
	}
	// Another tick of the disk's clock.
	time.Sleep(50 * time.Millisecond)
	path := filepath.Join(dir, dirRecords, filesIn(t, dir, dirRecords)[0])
	raw, _ := json.Marshal(plainSealed(id, 4))
	if err := errors.Join(os.Remove(path), os.WriteFile(path, raw, 0o600)); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := s.Record(id); err != nil || !ok || got.Revision != 4 {
		t.Errorf("revision %d, %v, %v", got.Revision, ok, err)
	}
}

// A crash part way through a write leaves the copy before, or both, and
// never half of one: a store opened after it goes by the newest whole one.
func TestAStoreAfterACrash(t *testing.T) {
	dir := t.TempDir()
	s := openAt(t, dir)
	id := NewID()
	if err := s.PutRecord(plainSealed(id, 1)); err != nil {
		t.Fatal(err)
	}
	// The file being written, cut short, and an older copy not yet
	// removed.
	half := filepath.Join(dir, dirRecords, "."+id+"~9.json-123")
	if err := os.WriteFile(half, []byte(`{"id":"`), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(plainSealed(id, 2))
	if err := os.WriteFile(filepath.Join(dir, dirRecords, id+"~7.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s = openAt(t, dir)
	if got, ok, err := s.Record(id); err != nil || !ok || got.Revision != 2 {
		t.Fatalf("%v, %v, %v", got.Revision, ok, err)
	}
	if err := s.PutRecord(plainSealed(id, 3)); err != nil {
		t.Fatal(err)
	}
	if files := filesIn(t, dir, dirRecords); !slices.Equal(files, []string{filepath.Base(half), id + "~8.json"}) {
		t.Errorf("the records are %v", files)
	}
}

// Many records put at once end as each put alone would, the refused ones
// refused.
func TestPutRecords(t *testing.T) {
	dir := t.TempDir()
	s := openAt(t, dir)
	old := NewID()
	if err := s.PutRecord(plainSealed(old, 5)); err != nil {
		t.Fatal(err)
	}
	held := NewID()
	if err := s.PutRecord(plainSealed(held, 1)); err != nil {
		t.Fatal(err)
	}
	sls := []Sealed{plainSealed(old, 4), plainSealed("../../evil", 1), plainSealed(held, 2)}
	for range 100 {
		sls = append(sls, plainSealed(NewID(), 1))
	}
	errs := s.PutRecords(sls)
	if !errors.Is(errs[0], ErrOlder) || !errors.Is(errs[1], ErrMalformed) {
		t.Errorf("refused with %v and %v", errs[0], errs[1])
	}
	if err := errors.Join(errs[2:]...); err != nil {
		t.Error(err)
	}
	for _, st := range []*Store{s, openAt(t, dir)} {
		all, err := st.Records()
		if err != nil || len(all) != 102 {
			t.Fatalf("%d records, %v", len(all), err)
		}
		if got, _, _ := st.Record(held); got.Revision != 2 {
			t.Errorf("revision %d", got.Revision)
		}
	}
	if files := filesIn(t, dir, dirRecords); len(files) != 102 {
		t.Errorf("%d files", len(files))
	}
}

// What the store hands out is the caller's own.
func TestWhatTheStoreHandsOutIsACopy(t *testing.T) {
	s := openAt(t, t.TempDir())
	sl := plainSealed(NewID(), 1)
	if err := s.PutRecord(sl); err != nil {
		t.Fatal(err)
	}
	if err := s.Queue(sl); err != nil {
		t.Fatal(err)
	}
	sl.Box[0] = 99
	one, _, _ := s.Record(sl.ID)
	one.Box[0] = 99
	all, _ := s.Records()
	all[0].Box[0] = 99
	out, _ := s.Outbox()
	out[0].Box[0] = 99
	one, _, _ = s.Record(sl.ID)
	out, _ = s.Outbox()
	if one.Box[0] != 1 || out[0].Box[0] != 1 {
		t.Error("a change to what was handed out changed the store")
	}
}

// BenchmarkStore puts one record in a store that holds as many as a relay
// takes, and reads one.
func BenchmarkStore(b *testing.B) {
	dir := b.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, dirRecords), 0o700); err != nil {
		b.Fatal(err)
	}
	ids := make([]string, 20000)
	for i := range ids {
		ids[i] = NewID()
		raw, _ := json.Marshal(plainSealed(ids[i], 1))
		if err := os.WriteFile(filepath.Join(dir, dirRecords, fmt.Sprintf("%s~%d.json", ids[i], i+1)), raw, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	s := openAt(b, dir)
	if _, err := s.Records(); err != nil {
		b.Fatal(err)
	}
	rev := uint64(1)
	b.Run("put one", func(b *testing.B) {
		for b.Loop() {
			rev++
			if err := s.PutRecord(plainSealed(ids[0], rev)); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("read one", func(b *testing.B) {
		for b.Loop() {
			if _, _, err := s.Record(ids[1]); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("read all", func(b *testing.B) {
		for b.Loop() {
			if _, err := s.Records(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
