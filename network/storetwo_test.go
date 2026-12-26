package network

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The tests here run a second process on the store: this test program
// again, which does what childDoes says and nothing else.
const childDoes, childDir, childIDs = "KAKEL_STORE_CHILD", "KAKEL_STORE_DIR", "KAKEL_STORE_IDS"

// TestTheOtherProcess is the second process, and no test of its own.
func TestTheOtherProcess(t *testing.T) {
	does := os.Getenv(childDoes)
	if does == "" {
		t.Skip("run by the tests that need a second process")
	}
	s := openAt(t, os.Getenv(childDir))
	ids := strings.Split(os.Getenv(childIDs), ",")
	fmt.Println("\nready")
	switch does {
	case "put":
		// Revision after revision of each, until it is told to stop.
		stop := make(chan struct{})
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); close(stop) }()
		for rev := uint64(2); ; rev++ {
			for _, id := range ids {
				if err := s.PutRecord(plainSealed(id, rev)); err != nil {
					t.Errorf("revision %d: %v", rev, err)
				}
			}
			select {
			case <-stop:
				fmt.Printf("\nlast %d\n", rev)
				return
			default:
			}
		}
	case "edit":
		editMany(t, s, ids)
	case "hold":
		s.mu.Lock()
		if err := s.held(func() error { fmt.Println("\nheld"); select {} }); err != nil {
			t.Error(err)
		}
	}
}

// child is the second process, running.
type child struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Scanner
}

// startChild starts one that does what does says in dir, with ids, and
// returns once it is ready.
func startChild(t *testing.T, does, dir string, ids ...string) *child {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestTheOtherProcess$", "-test.timeout=2m")
	cmd.Env = append(os.Environ(), childDoes+"="+does, childDir+"="+dir, childIDs+"="+strings.Join(ids, ","))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &child{cmd, in, bufio.NewScanner(out)}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	c.until(t, "ready")
	return c
}

// until reads what the process says up to the line that starts with word,
// and returns the rest of that line.
func (c *child) until(t *testing.T, word string) string {
	t.Helper()
	for c.out.Scan() {
		if rest, ok := strings.CutPrefix(c.out.Text(), word); ok {
			return strings.TrimSpace(rest)
		}
		if strings.Contains(c.out.Text(), "FAIL") || strings.Contains(c.out.Text(), "_test.go") {
			t.Errorf("the other process: %s", c.out.Text())
		}
	}
	t.Fatalf("the other process ended before it said %q", word)
	return ""
}

// wait waits for the process to end well.
func (c *child) wait(t *testing.T) {
	t.Helper()
	for c.out.Scan() {
		if l := c.out.Text(); l != "" && l != "PASS" {
			t.Logf("the other process: %s", l)
		}
	}
	if err := c.cmd.Wait(); err != nil {
		t.Errorf("the other process: %v", err)
	}
}

// One process writes records while the other puts many of its own: what the
// first wrote is seen at once, no older copy goes over it, and no reading
// fails as a file it named is gone.
func TestAStoreSeesWhatAnotherWrote(t *testing.T) {
	dir := t.TempDir()
	s := openAt(t, dir)
	ids := []string{NewID(), NewID(), NewID(), NewID()}
	for _, id := range ids {
		if err := s.PutRecord(plainSealed(id, 1)); err != nil {
			t.Fatal(err)
		}
	}
	const each = 150
	other := startChild(t, "put", dir, ids...)
	seen := map[string]uint64{}
	var mine []string
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		sls := make([]Sealed, each)
		for i := range sls {
			sls[i] = plainSealed(NewID(), 1)
			mine = append(mine, sls[i].ID)
		}
		if err := errors.Join(s.PutRecords(sls)...); err != nil {
			t.Fatal(err)
		}
		all, err := s.Records()
		if err != nil {
			t.Fatalf("read all: %v", err)
		}
		if len(all) != len(mine)+len(ids) {
			t.Fatalf("%d records, want %d", len(all), len(mine)+len(ids))
		}
		for _, id := range ids {
			got, ok, err := s.Record(id)
			if err != nil || !ok {
				t.Fatalf("%v, %v", ok, err)
			}
			if got.Revision < seen[id] {
				t.Fatalf("revision %d after %d", got.Revision, seen[id])
			}
			seen[id] = got.Revision
		}
	}
	// The last put and the other's last write go side by side.
	late := make(chan []error, 1)
	go func() {
		sls := make([]Sealed, 4*each)
		for i := range sls {
			sls[i] = plainSealed(NewID(), 1)
		}
		late <- s.PutRecords(sls)
	}()
	_ = other.in.Close()
	var last uint64
	if _, err := fmt.Sscan(other.until(t, "last"), &last); err != nil {
		t.Fatal(err)
	}
	other.wait(t)
	if err := errors.Join(<-late...); err != nil {
		t.Fatal(err)
	}
	t.Logf("the other process wrote %d revisions", last)
	for _, id := range ids {
		if got, _, err := s.Record(id); err != nil || got.Revision != last {
			t.Errorf("revision %d, want %d, %v", got.Revision, last, err)
		}
	}
	old := make([]Sealed, len(ids))
	for i, id := range ids {
		old[i] = plainSealed(id, last-1)
	}
	for _, err := range append(s.PutRecords(old), s.PutRecord(old[0])) {
		if !errors.Is(err, ErrOlder) {
			t.Errorf("an older copy put over the other process's: %v", err)
		}
	}
	for _, st := range []*Store{s, openAt(t, dir)} {
		for _, id := range ids {
			if got, _, _ := st.Record(id); got.Revision != last {
				t.Errorf("revision %d at the end", got.Revision)
			}
		}
	}
	if files := filesIn(t, dir, dirRecords); len(files) != len(mine)+4*each+len(ids) {
		t.Errorf("%d files", len(files))
	}
}

// edits is how many edits each of two processes makes.
const edits = 150

// editMany edits ids at random, each edit on top of the one before it,
// whoever made that: the box counts them.
func editMany(t *testing.T, s *Store, ids []string) {
	for range edits {
		if _, err := s.Edit(ids[rand.IntN(len(ids))], oneMore); err != nil {
			t.Error(err)
		}
	}
}

// oneMore is the edit after held.
func oneMore(held Sealed, _ bool) (Sealed, error) {
	next := plainSealed(held.ID, held.Revision+1)
	next.Box = fmt.Append(nil, held.count()+1)
	next.Sig = fmt.Append(nil, rand.Uint64())
	return next, nil
}

func (s Sealed) count() (n int) {
	_, _ = fmt.Sscan(string(s.Box), &n)
	return n
}

// Two processes edit the same records at once: each edit is made on top of
// the last, and none is lost.
func TestTwoProcessesLoseNoEdit(t *testing.T) {
	dir := t.TempDir()
	s := openAt(t, dir)
	ids := []string{NewID(), NewID(), NewID()}
	for _, id := range ids {
		sl := plainSealed(id, 1)
		sl.Box = []byte("0")
		if err := s.PutRecord(sl); err != nil {
			t.Fatal(err)
		}
	}
	other := startChild(t, "edit", dir, ids...)
	editMany(t, s, ids)
	other.wait(t)
	n := 0
	want := map[string]uint64{}
	for _, id := range ids {
		sl, _, err := s.Record(id)
		if err != nil || int(sl.Revision) != sl.count()+1 {
			t.Errorf("revision %d after %d edits, %v", sl.Revision, sl.count(), err)
		}
		n += sl.count()
		want[id] = sl.Revision
	}
	if n != 2*edits {
		t.Errorf("%d edits are in the records, want %d", n, 2*edits)
	}
	out, err := s.Outbox()
	if err != nil || len(out) != 2*edits {
		t.Fatalf("%d edits wait, %v", len(out), err)
	}
	top := map[string]uint64{}
	for _, sl := range out {
		top[sl.ID] = max(top[sl.ID], sl.Revision)
	}
	if !maps.Equal(top, want) {
		t.Errorf("the newest waiting are %v, want %v", top, want)
	}
}

// A process that is stopped while it holds the lock keeps a read waiting
// for a moment only, and a write not for ever. Once it is killed nothing is
// locked.
func TestAProcessThatHoldsTheLock(t *testing.T) {
	dir := t.TempDir()
	s := openAt(t, dir)
	id := NewID()
	if err := s.PutRecord(plainSealed(id, 1)); err != nil {
		t.Fatal(err)
	}
	other := startChild(t, "hold", dir)
	other.until(t, "held")
	began := time.Now()
	for _, st := range []*Store{s, openAt(t, dir)} {
		for range 10 {
			if got, ok, err := st.Record(id); err != nil || !ok || got.Revision != 1 {
				t.Fatalf("%+v, %v, %v", got, ok, err)
			}
		}
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("twenty reads took %v", took)
	}
	began = time.Now()
	if err := s.PutRecord(plainSealed(id, 2)); !errors.Is(err, ErrBusy) {
		t.Errorf("a write went through: %v", err)
	}
	if took := time.Since(began); took > writeWait+2*time.Second {
		t.Errorf("a write waited %v", took)
	}
	if err := other.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = other.cmd.Wait()
	began = time.Now()
	if err := s.PutRecord(plainSealed(id, 2)); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("a write after it was killed took %v", took)
	}
}

// On a disk that never changes a folder's time, as FAT on Windows, or keeps
// it to two seconds, another store's writes are seen all the same.
func TestAFoldersTimeIsNotTrusted(t *testing.T) {
	dir := t.TempDir()
	a, b := openAt(t, dir), openAt(t, dir)
	id := NewID()
	at := time.Now().Add(-time.Hour)
	still := func() {
		t.Helper()
		for _, d := range []string{dirRecords, dirOutbox} {
			if err := os.Chtimes(dir+"/"+d, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	still()
	for rev := uint64(1); rev <= 6; rev++ {
		w, r := a, b
		if rev%2 == 0 {
			w, r = b, a
		}
		if _, _, err := r.Record(id); err != nil {
			t.Fatal(err)
		}
		sl := plainSealed(id, rev)
		if err := errors.Join(w.PutRecord(sl), w.Queue(sl)); err != nil {
			t.Fatal(err)
		}
		still()
		if rev > 1 {
			if err := r.PutRecord(plainSealed(id, rev-1)); !errors.Is(err, ErrOlder) {
				t.Fatalf("revision %d went over %d: %v", rev-1, rev, err)
			}
		}
		got, _, err := r.Record(id)
		out, err2 := r.Outbox()
		if err != nil || err2 != nil || got.Revision != rev || len(out) != int(rev) {
			t.Fatalf("revision %d and %d edits, want %d, %v, %v", got.Revision, len(out), rev, err, err2)
		}
		still()
	}
}

// What was decided on one copy doesn't go over another process's edit made
// since, and drops none of its edits.
func TestAnEditMadeMeanwhileIsKept(t *testing.T) {
	dir := t.TempDir()
	a, b := openAt(t, dir), openAt(t, dir)
	id := NewID()
	first := plainSealed(id, 4)
	first.Sig = []byte("first")
	if err := errors.Join(a.PutRecord(first), a.Queue(first)); err != nil {
		t.Fatal(err)
	}
	edit, err := b.Edit(id, oneMore)
	if err != nil {
		t.Fatal(err)
	}
	theirs := plainSealed(id, 9)
	theirs.Sig = []byte("theirs")
	for name, err := range map[string]error{
		"GiveWay":        a.GiveWay(theirs, first.Sig),
		"Settle":         a.Settle(theirs, first.Sig),
		"PutRecordsOver": a.PutRecordsOver([]Sealed{theirs}, [][]byte{first.Sig})[0],
	} {
		if !errors.Is(err, ErrChanged) {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, _, _ := a.Record(id)
	out, _ := a.Outbox()
	if string(got.Sig) != string(edit.Sig) || len(out) != 2 {
		t.Errorf("revision %d is held, and %d edits wait", got.Revision, len(out))
	}
	if err := a.GiveWay(theirs, edit.Sig); err != nil {
		t.Fatal(err)
	}
	if out, _ := a.Outbox(); len(out) != 0 {
		t.Errorf("%d edits wait", len(out))
	}
}

// A record twice in one call ends at the newest.
func TestPutRecordsOfOneRecord(t *testing.T) {
	s := openAt(t, t.TempDir())
	id := NewID()
	errs := s.PutRecords([]Sealed{plainSealed(id, 3), plainSealed(id, 2), plainSealed(id, 4)})
	if errs[0] != nil || !errors.Is(errs[1], ErrOlder) || errs[2] != nil {
		t.Errorf("%v", errs)
	}
	if got, _, _ := s.Record(id); got.Revision != 4 {
		t.Errorf("revision %d", got.Revision)
	}
}

// A write that waits for the lock another process holds doesn't hold up
// this process's reads meanwhile, as the window reads the store while it
// draws.
func TestAWaitingWriteHoldsUpNoRead(t *testing.T) {
	dir := t.TempDir()
	s := openAt(t, dir)
	id := NewID()
	if err := s.PutRecord(plainSealed(id, 1)); err != nil {
		t.Fatal(err)
	}
	other := startChild(t, "hold", dir)
	other.until(t, "held")
	wrote := make(chan error, 1)
	go func() { wrote <- s.PutRecord(plainSealed(id, 2)) }()
	// The write is waiting by now.
	time.Sleep(200 * time.Millisecond)
	for i := range 5 {
		began := time.Now()
		if got, ok, err := s.Record(id); err != nil || !ok || got.Revision != 1 {
			t.Fatalf("%+v, %v, %v", got, ok, err)
		}
		// The first may wait readWait for the lock; then it is taken for stuck.
		if took, most := time.Since(began), readWait+200*time.Millisecond; i > 0 && took > 200*time.Millisecond || took > most {
			t.Errorf("read %d took %v while a write waited", i, took)
		}
	}
	if err := other.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = other.cmd.Wait()
	if err := <-wrote; err != nil && !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}
