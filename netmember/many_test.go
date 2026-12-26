package netmember

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// many is how many records the benchmarks here run with: as many as a
// relay takes, with room for a few more, or KAKEL_MANY.
func many() int {
	if n, err := strconv.Atoi(os.Getenv("KAKEL_MANY")); err == nil {
		return n
	}
	return 19900
}

// sealMany seals n shared machines as k.
func sealMany(tb testing.TB, k *Member, n int) []network.Sealed {
	tb.Helper()
	r, err := k.Roster()
	if err != nil {
		tb.Fatal(err)
	}
	key, err := k.dataKey(r)
	if err != nil {
		tb.Fatal(err)
	}
	out := make([]network.Sealed, n)
	for i := range out {
		body, _ := json.Marshal(map[string]string{"name": fmt.Sprintf("machine %d", i), "host": fmt.Sprintf("host%d.example.net", i), "user": "somebody"})
		sr, err := network.SignRecord(r.Network, network.Record{ID: network.NewID(), Kind: network.KindMachine, Revision: 1,
			Writer: k.Info.Device, Time: 1, Body: body}, k.Keys.Device)
		if err != nil {
			tb.Fatal(err)
		}
		if out[i], err = network.Seal(r, sr, key, k.Info.Device, k.Keys.Device); err != nil {
			tb.Fatal(err)
		}
	}
	return out
}

// putMany writes sls straight into k's store, as the files the store
// keeps, and opens it again: putting them one by one is what is measured.
func putMany(tb testing.TB, k *Member, sls []network.Sealed, outbox bool) {
	tb.Helper()
	dir := filepath.Join(k.Dir, storeDir)
	for i, sl := range sls {
		raw, err := json.Marshal(sl)
		if err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "records", fmt.Sprintf("%s~%d.json", sl.ID, 1000+i)), raw, 0o600); err != nil {
			tb.Fatal(err)
		}
		if outbox {
			if err := os.WriteFile(filepath.Join(dir, "outbox", fmt.Sprintf("%d.json", 1000+len(sls)+i)), raw, 0o600); err != nil {
				tb.Fatal(err)
			}
		}
	}
	var err error
	if k.Store, err = network.OpenStore(dir); err != nil {
		tb.Fatal(err)
	}
}

// giveMany pushes sls to k's relay, in parts it takes.
func giveMany(tb testing.TB, k *Member, sls []network.Sealed) {
	tb.Helper()
	c, err := k.Client()
	if err != nil {
		tb.Fatal(err)
	}
	defer c.Close()
	for len(sls) > 0 {
		n := min(len(sls), 500)
		var p relay.RecordPush
		for _, sl := range sls[:n] {
			p.Records = append(p.Records, relay.PushedRecord{Sealed: sl})
		}
		if err := c.PushRecords(ctxOf(tb), p); err != nil {
			tb.Fatal(err)
		}
		sls = sls[n:]
	}
}

// syncSince syncs k with its relay from since.
func syncSince(tb testing.TB, k *Member, since uint64) (uint64, SyncReport) {
	tb.Helper()
	c, err := k.Client()
	if err != nil {
		tb.Fatal(err)
	}
	defer c.Close()
	next, rep, err := k.Sync(tb.Context(), c, since)
	if err != nil {
		tb.Fatalf("sync: %v", err)
	}
	return next, rep
}

// One edit, sent, with as many records held here and on the relay.
func BenchmarkOneEdit(b *testing.B) {
	k, _, _ := create(b, startRelay(b))
	sls := sealMany(b, k, many())
	giveMany(b, k, sls)
	putMany(b, k, sls, false)
	next, _ := syncSince(b, k, 0)
	b.Run("write", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			if _, err := k.Write(sls[0].ID, network.KindMachine, "", []byte(`{"name":"x"}`), false); err != nil {
				b.Fatal(err)
			}
		}
	})
	next, _ = syncSince(b, k, next)
	b.Run("write and sync", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			if _, err := k.Write(sls[1].ID, network.KindMachine, "", []byte(`{"name":"x"}`), false); err != nil {
				b.Fatal(err)
			}
			var rep SyncReport
			if next, rep = syncSince(b, k, next); rep.Sent != 1 {
				b.Fatalf("%+v", rep)
			}
		}
	})
	b.Run("sync of nothing", func(b *testing.B) {
		for b.Loop() {
			next, _ = syncSince(b, k, next)
		}
	})
	b.Run("full sync", func(b *testing.B) {
		for b.Loop() {
			syncSince(b, k, 0)
		}
	})
	b.Run("names", func(b *testing.B) {
		for b.Loop() {
			k.Names()
		}
	})
}

// A kakel with nothing takes everything the relay holds.
func BenchmarkTakeAll(b *testing.B) {
	for b.Loop() {
		b.StopTimer()
		k, _, _ := create(b, startRelay(b))
		n := many()
		giveMany(b, k, sealMany(b, k, n))
		b.StartTimer()
		if _, rep := syncSince(b, k, 0); rep.Took != n {
			b.Fatalf("took %d", rep.Took)
		}
	}
}

// A kakel whose every record waits sends them all.
func BenchmarkSendAll(b *testing.B) {
	for b.Loop() {
		b.StopTimer()
		k, _, _ := create(b, startRelay(b))
		n := many()
		putMany(b, k, sealMany(b, k, n), true)
		b.StartTimer()
		if _, rep := syncSince(b, k, 0); rep.Sent < n || rep.Waiting != 0 {
			b.Fatalf("sent %d, %d wait", rep.Sent, rep.Waiting)
		}
	}
}
