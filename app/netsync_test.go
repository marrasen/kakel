package app

import (
	"bytes"
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// lockedBuf is a buffer the log writes to from many goroutines.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A kakel of the network pulls what another changed as the relay tells
// it, says "Synced" at the foot of the Machines pane, and writes an edit
// of its own that lost to a later one to the Window Log.
func TestTheAppSyncsAndSaysSo(t *testing.T) {
	logged := &lockedBuf{}
	was := log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(was) })
	l := startNetLaptop(t)
	desk := netApp(t)
	l.joined(t, desk, network.RoleAdmin)
	waitAll(t, "the desktop to say it is synced", func() bool { return desk.st.Network.Sync == "Synced" }, desk)
	if desk.st.Network.SyncTone != "synced" {
		t.Fatalf("tone %q", desk.st.Network.SyncTone)
	}

	id := network.NewID()
	write := func(name string) {
		body, _ := json.Marshal(map[string]string{"name": name})
		if _, err := l.m.Write(id, network.KindMachine, "", body, false); err != nil {
			t.Fatal(err)
		}
		if _, err := l.m.PullRecords(t.Context(), 0); err != nil {
			t.Fatal(err)
		}
	}
	write("picard")
	m := desk.net.m
	waitAll(t, "the desktop to pull picard", func() bool {
		_, ok, _ := m.Store.Record(id)
		return ok
	}, desk)

	// The desktop edits picard, and the laptop does a moment later.
	body, _ := json.Marshal(map[string]string{"name": "the desktop's"})
	desk.net.mu.Lock()
	_, err := m.Write(id, network.KindMachine, "", body, false)
	desk.net.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	write("the laptop's")
	waitAll(t, "the desktop's edit that lost in the Window Log", func() bool {
		return strings.Contains(logged.String(), "This kakel's edit of the shared machine \"the desktop's\"")
	}, desk)
	waitAll(t, "the desktop to say it is synced again", func() bool { return desk.st.Network.Sync == "Synced" }, desk)
	if !strings.Contains(logged.String(), "lost to laptop's later edit") {
		t.Fatalf("the Window Log says:\n%s", logged.String())
	}
}

// The foot of the Machines pane says the sync state in words.
func TestSyncWords(t *testing.T) {
	for _, c := range []struct {
		reached, synced bool
		waiting         int
		problem, stale  string
		words, tone     string
	}{
		{true, true, 0, "", "", "Synced", "synced"},
		{true, false, 0, "", "", "Syncing…", "busy"},
		{false, false, 2, "", "", "2 changes waiting: the relay can't be reached", "waiting"},
		{false, true, 1, "", "", "1 change waiting: the relay can't be reached", "waiting"},
		{false, false, 0, "", "", "The relay can't be reached: working from this kakel's copy", "away"},
		{true, true, 0, "", "x", "Refused an old copy the relay offered: see the Window Log", "problem"},
		{true, false, 3, "refused", "", "3 changes waiting: the relay didn't take them, see the Window Log", "waiting"},
		{true, false, 3, "", "", "Sending 3 changes…", "busy"},
		{true, false, 1, "", "", "Sending 1 change…", "busy"},
		{true, false, 0, "refused", "", "Not synced: see the Window Log", "problem"},
	} {
		words, tone := syncWords(c.reached, c.synced, c.waiting, c.problem, c.stale)
		if words != c.words || tone != c.tone {
			t.Errorf("%+v: %q, %q", c, words, tone)
		}
	}
}

// The acceptance line: the relay's roster and records wiped and the
// relay started again; a kakel holding the control socket gives it its
// copy back within a minute, with no click.
func TestAWipedRelayIsFilledAgainByItself(t *testing.T) {
	l := startNetLaptop(t)
	srv := netApp(t)
	l.joined(t, srv, network.RoleServer)
	waitAll(t, "the server to say it is synced", func() bool { return srv.st.Network.Sync == "Synced" }, srv)
	c, err := l.m.Client()
	if err != nil {
		t.Fatal(err)
	}
	addr := c.Addr
	c.Close()
	before, err := c.Records(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}

	_ = l.srv.Close()
	for _, f := range []string{relay.RosterFile, relay.RecordsFile} {
		if err := os.Remove(filepath.Join(l.dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	s, err := relay.NewNetworkServer(l.dir)
	if err != nil {
		t.Fatal(err)
	}
	var ln net.Listener
	for range 50 {
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	wiped := time.Now()

	waitAll(t, "the relay to hold the records again", func() bool {
		p, err := c.Records(t.Context(), 0)
		return err == nil && len(p.Records) >= len(before.Records)
	}, srv)
	if took := time.Since(wiped); took > time.Minute {
		t.Fatalf("the relay was filled again after %v", took)
	}
	waitAll(t, "the server to say it is synced again", func() bool { return srv.st.Network.Sync == "Synced" }, srv)
}
