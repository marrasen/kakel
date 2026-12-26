package app

import (
	"bytes"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
)

// A kakel online stays seen now in seen.json while it stays online, not
// only once it goes: a restart an hour after it closed says an hour ago
// (S9). A seen.json that won't write is logged.
func TestSeenIsKeptWhileAKakelStaysOnline(t *testing.T) {
	var logged bytes.Buffer
	was := log.Writer()
	log.SetOutput(&lockedWriter{w: io.MultiWriter(&logged, testWriter{t})})
	t.Cleanup(func() { log.SetOutput(was) })
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	a.net.online = map[string]bool{"desk": true, "attic": false}
	a.net.seen = map[string]time.Time{"attic": time.Now().Add(-48 * time.Hour)}
	before := time.Now()
	a.netSeenNow()
	seen := netLoadSeen(l.m)
	if got := seen["desk"]; got.Before(before.Add(-time.Second)) {
		t.Fatalf("seen.json says desk was seen %v, want now", got)
	}
	if got := seen["attic"]; time.Since(got) < 47*time.Hour {
		t.Errorf("seen.json says attic, offline, was seen %v: an offline kakel is not seen now", got)
	}

	// No kakel online: nothing to write.
	a.net.online = map[string]bool{}
	path := filepath.Join(l.m.Dir, seenFile)
	must(t, os.Remove(path))
	a.netSeenNow()
	if _, err := os.Stat(path); err == nil {
		t.Error("seen.json was written with no kakel online")
	}

	// A file that won't write is logged, once.
	must(t, os.Mkdir(path, 0o700))
	must(t, os.WriteFile(filepath.Join(path, "in-the-way"), nil, 0o600))
	a.net.online = map[string]bool{"desk": true}
	a.netSeenNow()
	a.netSeenNow()
	if n := strings.Count(loggedNow(&logged), "couldn't keep when your computers were last seen"); n != 1 {
		t.Errorf("a failed write is logged %d times, want once:\n%s", n, loggedNow(&logged))
	}
}
