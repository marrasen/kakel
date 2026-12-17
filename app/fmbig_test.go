package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/gunim/filemanager"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/vfs"
	"github.com/pkg/sftp"
)

// slowLink is one end of a connection whose writes each arrive delay later, and which counts the most writes on
// their way at once.
type slowLink struct {
	net.Conn
	delay time.Duration
	queue chan slowWrite

	mu       sync.Mutex
	on, most int
}

type slowWrite struct {
	at   time.Time
	data []byte
}

func newSlowLink(c net.Conn, delay time.Duration) *slowLink {
	l := &slowLink{Conn: c, delay: delay, queue: make(chan slowWrite, 1<<16)}
	go func() {
		for w := range l.queue {
			time.Sleep(time.Until(w.at))
			if _, err := l.Conn.Write(w.data); err != nil {
				return
			}
			l.mu.Lock()
			l.on--
			l.mu.Unlock()
		}
	}()
	return l
}

func (l *slowLink) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.on++
	l.most = max(l.most, l.on)
	l.mu.Unlock()
	l.queue <- slowWrite{at: time.Now().Add(l.delay), data: bytes.Clone(p)}
	return len(p), nil
}

// mostOn is the most writes there have been on their way at once.
func (l *slowLink) mostOn() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.most
}

// slowServer is this machine's files over SFTP with a round trip of twice delay, in the file manager, and the
// link this machine writes to it on.
func slowServer(t *testing.T, delay time.Duration) (*fmFS, *slowLink) {
	t.Helper()
	here, there := net.Pipe()
	server, err := sftp.NewServer(newSlowLink(there, delay))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve() }()
	link := newSlowLink(here, delay)
	client, err := sftp.NewClientPipe(link, link)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	return newFMFS(serverFS+"slow", vfs.NewSFTP("slow", nil, client, client.Close)), link
}

// A file the file manager writes on a server takes a ReadFrom that keeps many writes on their way, where Write
// sends one after another.
func TestABigFileWrittenOnAServerKeepsManyWritesGoing(t *testing.T) {
	dir := testhome.Dir(t)
	m, link := slowServer(t, 5*time.Millisecond)
	body := make([]byte, 4<<20)
	_, _ = rand.Read(body)
	w, err := m.Create(filepath.ToSlash(dir) + "/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	rf, ok := w.(io.ReaderFrom)
	if !ok {
		t.Fatal("the file has no ReadFrom")
	}
	// Hidden behind a plain reader, as a pipe is, so nothing says how long it is.
	if _, err := rf.ReadFrom(struct{ io.Reader }{bytes.NewReader(body)}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "big.bin"))
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("the file holds %d bytes, %v", len(got), err)
	}
	if link.mostOn() < 16 {
		t.Fatalf("at most %d writes were on their way at once", link.mostOn())
	}
}

// A zip the file manager writes on a server keeps many writes on their way, rather than one round trip for each
// few kilobytes the zip writer hands on.
func TestAZipWrittenOnAServerKeepsManyWritesGoing(t *testing.T) {
	dir := testhome.Dir(t)
	body := make([]byte, 4<<20)
	_, _ = rand.Read(body)
	src := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(src, body, 0o644); err != nil {
		t.Fatal(err)
	}
	m, link := slowServer(t, 5*time.Millisecond)
	err := filemanager.ZipFiles(context.Background(), filemanager.LocalFS(), []string{src}, m, filepath.ToSlash(dir), "big.zip", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(filepath.Join(dir, "big.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("the zip holds %d bytes, %v", len(got), err)
	}
	if link.mostOn() < 16 {
		t.Fatalf("at most %d writes were on their way at once", link.mostOn())
	}
}
