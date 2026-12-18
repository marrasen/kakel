//go:build !js

package relay

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

// fullRecords is a relay's records with as many in them as it takes.
func fullRecords(tb testing.TB) *records {
	tb.Helper()
	rs, err := readRecords(filepath.Join(tb.TempDir(), RecordsFile))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { rs.close() })
	for n := 0; n < mostRecords; n += 1000 {
		var lines []logLine
		for range 1000 {
			lines = append(lines, aLine(network.NewID(), 1, 400))
		}
		if err := rs.add(lines); err != nil {
			tb.Fatal(err)
		}
	}
	return rs
}

// aLine is a record's line, with a box of size bytes.
func aLine(id string, rev uint64, size int) logLine {
	return logLine{Record: &network.Sealed{ID: id, Kind: network.KindMachine, Revision: rev, Epoch: 1,
		Nonce: bytes.Repeat([]byte{1}, 24), Box: bytes.Repeat([]byte{2}, size), Sealer: network.NewID(), Sig: bytes.Repeat([]byte{3}, 64)}}
}

func BenchmarkFullRelay(b *testing.B) {
	rs := fullRecords(b)
	id := ""
	for k := range rs.held {
		id = k
		break
	}
	rev := uint64(1)
	b.Run("add one", func(b *testing.B) {
		for b.Loop() {
			rev++
			if err := rs.add([]logLine{aLine(id, rev, 400)}); err != nil {
				b.Fatal(err)
			}
		}
	})
	s := &NetworkServer{records: rs, pullBytes: mostPullBytes}
	b.Run("pull of one", func(b *testing.B) {
		for b.Loop() {
			w := httptest.NewRecorder()
			s.serveRecords(w, httptest.NewRequest(http.MethodGet, "/records?since="+strconv.FormatUint(rs.seq-1, 10), nil))
			if w.Code != http.StatusOK {
				b.Fatal(w.Code)
			}
		}
	})
	b.Run("pull of all", func(b *testing.B) {
		for b.Loop() {
			s.serveRecords(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/records?since=0", nil))
		}
	})
	b.Run("open", func(b *testing.B) {
		for b.Loop() {
			again, err := readRecords(rs.path)
			if err != nil {
				b.Fatal(err)
			}
			again.close()
		}
	})
}

// What a pull reads from the records' order is what is held after a
// revision, however the records changed, before a restart and after.
func TestAPullReadsWhatChanged(t *testing.T) {
	rs, err := readRecords(filepath.Join(t.TempDir(), RecordsFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.close() })
	ids := make([]string, 60)
	for i := range ids {
		ids[i] = network.NewID()
	}
	check := func() {
		t.Helper()
		for _, since := range []uint64{0, rs.seq / 3, rs.seq - 1, rs.seq, rs.seq + 9} {
			var want, got []uint64
			for _, held := range []map[string]logLine{rs.held, rs.heads} {
				for _, l := range held {
					if l.Seq > since {
						want = append(want, l.Seq)
					}
				}
			}
			slices.Sort(want)
			for l := range rs.after(since) {
				got = append(got, l.Seq)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("after %d of %d: %v, want %v", since, rs.seq, got, want)
			}
		}
		if len(rs.order) > 2*(len(rs.held)+len(rs.heads))+66 {
			t.Fatalf("%d places for %d lines", len(rs.order), len(rs.held)+len(rs.heads))
		}
	}
	for i := range 2000 {
		var lines []logLine
		for range 1 + rand.IntN(3) {
			l := aLine(ids[rand.IntN(len(ids))], uint64(i+1), 50)
			l.Record.Epoch = 1 + uint64(rand.IntN(2))
			lines = append(lines, l)
		}
		if i%5 == 0 {
			lines = append(lines, logLine{Head: &network.SignedHead{Data: []byte("x")}, Writer: ids[rand.IntN(3)], HeadSeq: uint64(i)})
		}
		if err := rs.add(lines); err != nil {
			t.Fatal(err)
		}
		if i%100 == 0 {
			check()
		}
		if i%700 == 0 {
			if err := rs.dropAbove(1); err != nil {
				t.Fatal(err)
			}
			check()
		}
	}
	live, n := rs.live, len(rs.held)
	rs.close()
	if rs, err = readRecords(rs.path); err != nil {
		t.Fatal(err)
	}
	check()
	if rs.live != live || len(rs.held) != n {
		t.Errorf("read back %d records of %d bytes, not %d of %d", len(rs.held), rs.live, n, live)
	}
}

// A head naming every record a relay may hold is a line of over 1 MiB in
// the log. It, and what comes after it, are there after a restart.
func TestALongHeadSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), RecordsFile)
	rs, err := readRecords(path)
	if err != nil {
		t.Fatal(err)
	}
	a, b, w := network.NewID(), network.NewID(), network.NewID()
	head := logLine{Head: &network.SignedHead{Data: bytes.Repeat([]byte("x"), 900<<10)}, Writer: w, HeadSeq: 1}
	for _, l := range []logLine{aLine(a, 1, 50), head, aLine(b, 1, 50)} {
		if err := rs.add([]logLine{l}); err != nil {
			t.Fatal(err)
		}
	}
	rs.close()
	for range 2 {
		if rs, err = readRecords(path); err != nil {
			t.Fatal(err)
		}
		rs.close()
		if len(rs.held) != 2 || len(rs.heads) != 1 || rs.seq != 3 {
			t.Fatalf("%d records and %d heads, to revision %d", len(rs.held), len(rs.heads), rs.seq)
		}
	}
}

// The log is written again whole only once as much was added as it held:
// the bytes written stay in step with the bytes pushed.
func TestTheLogIsSeldomWrittenAgain(t *testing.T) {
	rs := fullRecords(t)
	var ids []string
	for id := range rs.held {
		ids = append(ids, id)
	}
	times, whole := 0, rs.whole
	for i := range 3000 {
		// Small records, whose JSON is far longer than what is counted.
		if err := rs.add([]logLine{aLine(ids[i%len(ids)], uint64(i+2), 1)}); err != nil {
			t.Fatal(err)
		}
		if rs.whole != whole {
			times, whole = times+1, rs.whole
		}
	}
	if times > 1 {
		t.Errorf("written again %d times", times)
	}
}

// Size is never less than what the relay counts.
func TestARecordsSizeInAPush(t *testing.T) {
	for _, pr := range []PushedRecord{
		{Sealed: *aLine(network.NewID(), 1, 1).Record},
		{Base: 1<<64 - 1, Sealed: network.Sealed{ID: network.NewID(), Kind: strings.Repeat("<", 64), Revision: 1<<64 - 1, Epoch: 1<<64 - 1,
			Nonce: make([]byte, 24), Box: make([]byte, 1000), Sealer: network.NewID(), Sig: make([]byte, 64)}},
		{Sealed: *aLine(network.NewID(), 1, MostRecordBytes).Record},
	} {
		b, err := json.Marshal(pr)
		if err != nil {
			t.Fatal(err)
		}
		if n := pr.Size(); n < len(b)+1 || n > len(b)+512 {
			t.Errorf("counted as %d, and takes %d", n, len(b))
		}
	}
}
