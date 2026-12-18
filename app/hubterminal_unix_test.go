//go:build unix

package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The line kakel -serve -hub makes holds the claim token, so it is
// printed on a terminal alone, whoever started kakel: not into systemd's
// journal, a container's log or a file, where what to type is said.
func TestTheHubsLineIsPrintedOnATerminalAlone(t *testing.T) {
	s, _ := serveHubApp(t)
	t.Setenv("JOURNAL_STREAM", "")
	t.Setenv("INVOCATION_ID", "")
	for _, c := range []struct {
		name string
		// open gives what kakel prints on, and what reads it after.
		open func(t *testing.T) (*os.File, func() string)
	}{
		{"a file", func(t *testing.T) (*os.File, func() string) {
			f, err := os.Create(filepath.Join(t.TempDir(), "out"))
			if err != nil {
				t.Fatal(err)
			}
			return f, func() string { b, _ := os.ReadFile(f.Name()); return string(b) }
		}},
		{"a pipe", func(t *testing.T) (*os.File, func() string) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			return w, func() string { _ = w.Close(); b, _ := io.ReadAll(r); _ = r.Close(); return string(b) }
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// As a first start: no line was made yet.
			s.hubClose()
			dir, _ := s.hubDir()
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			f, said := c.open(t)
			defer func() { _ = f.Close() }()
			s.out = f
			logged := logInto(t)
			if err := s.serveHub(); err != nil {
				t.Fatal(err)
			}
			got := said()
			if hubLineIn.MatchString(got) {
				t.Errorf("the line was printed:\n%s", got)
			}
			if !strings.Contains(got, "Type kakel -hub-claim") {
				t.Errorf("it doesn't say what to type:\n%s", got)
			}
			if hubLineIn.MatchString(logged.String()) {
				t.Errorf("the line was logged")
			}
		})
	}
	tty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no terminal to be had: %v", err)
	}
	defer func() { _ = tty.Close() }()
	if keptSomewhere(tty) {
		t.Error("a terminal is taken for a log")
	}
}
