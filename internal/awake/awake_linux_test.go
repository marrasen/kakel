package awake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeInhibit puts a systemd-inhibit of script's on PATH: the tests never
// hold the real computer's sleep.
func fakeInhibit(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "systemd-inhibit"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Let go, the hold ends as its input closes, and nothing says it was
// lost.
func TestInhibitLetGo(t *testing.T) {
	fakeInhibit(t, "exec cat")
	lost := make(chan error, 1)
	release, err := inhibit("the hub", func(err error) { lost <- err })
	if err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case err := <-lost:
		t.Fatalf("let go, it was said lost: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
}

// systemd-inhibit ending by itself is said, with what it said.
func TestInhibitLost(t *testing.T) {
	fakeInhibit(t, "sleep 0.6; echo 'the bus went away' >&2; exit 1")
	lost := make(chan error, 1)
	release, err := inhibit("the hub", func(err error) { lost <- err })
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	select {
	case err := <-lost:
		if !strings.Contains(err.Error(), "the bus went away") {
			t.Fatalf("lost, it says %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("systemd-inhibit ended, and nothing said so")
	}
}

// One that says no at once is an error, not a hold.
func TestInhibitRefused(t *testing.T) {
	fakeInhibit(t, "echo 'Failed to inhibit: no bus' >&2; exit 1")
	if _, err := inhibit("the hub", func(error) { t.Error("a refusal was said lost") }); err == nil ||
		!strings.Contains(err.Error(), "no bus") {
		t.Fatalf("refused, it says %v", err)
	}
}
