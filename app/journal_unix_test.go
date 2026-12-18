//go:build unix

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The line kakel -serve -hub makes holds the claim token, so it isn't
// printed into systemd's journal, nor into a service's file: what to type
// is. Anywhere else it is printed.
func TestTheHubsLineStaysOutOfTheJournal(t *testing.T) {
	s, _ := serveHubApp(t)
	for _, c := range []struct {
		name    string
		env     func(stream string) (key, value string)
		printed bool
	}{
		{"the journal", func(st string) (string, string) { return "JOURNAL_STREAM", st }, false},
		{"a service's file", func(string) (string, string) { return "INVOCATION_ID", "0123" }, false},
		{"a file, the journal elsewhere", func(string) (string, string) { return "JOURNAL_STREAM", "1:2" }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("JOURNAL_STREAM", "")
			t.Setenv("INVOCATION_ID", "")
			f, err := os.Create(filepath.Join(t.TempDir(), "out"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			st, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			sys := st.Sys().(*syscall.Stat_t)
			t.Setenv(c.env(fmt.Sprintf("%d:%d", sys.Dev, sys.Ino)))
			// As a first start: no line was made yet.
			s.hubClose()
			dir, _ := s.hubDir()
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			s.out = f
			logged := logInto(t)
			if err := s.serveHub(); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatal(err)
			}
			if got := hubLineIn.MatchString(string(b)); got != c.printed {
				t.Errorf("the line printed is %v:\n%s", got, b)
			}
			if !c.printed && !strings.Contains(string(b), "Type kakel -hub-claim") {
				t.Errorf("it doesn't say what to type:\n%s", b)
			}
			if hubLineIn.MatchString(logged.String()) {
				t.Errorf("the line was logged")
			}
		})
	}
}
