package testhome

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

// Every way Go finds the user's folders leads into the test's home.
// On Windows os.UserHomeDir reads USERPROFILE: a helper that moved
// only HOME let a test write into the real home there.
func TestNewMovesEveryHomeFolder(t *testing.T) {
	home := New(t)

	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Errorf("os.UserHomeDir is %q, %v, want %q", got, err, home)
	}
	if got, err := os.UserConfigDir(); err != nil || !inside(got, home) {
		t.Errorf("os.UserConfigDir is %q, %v, want a folder in %q", got, err, home)
	}
	for _, name := range Vars {
		if got := os.Getenv(name); got != "" && !inside(got, home) {
			t.Errorf("%s is %q, want a folder in %q", name, got, home)
		}
	}
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		if os.Getenv(name) == "" {
			t.Errorf("%s is empty, want a folder in %q", name, home)
		}
	}
}

// Main moves the same folders for the whole package, before any test
// runs.
func TestMainMovesEveryHomeFolder(t *testing.T) {
	home := Made()
	if home == "" {
		t.Fatal("Main gave the tests no home")
	}
	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Errorf("os.UserHomeDir is %q, %v, want %q", got, err, home)
	}
	if got, err := os.UserConfigDir(); err != nil || !inside(got, home) {
		t.Errorf("os.UserConfigDir is %q, %v, want a folder in %q", got, err, home)
	}
	if got := os.Getenv("LOCALAPPDATA"); !inside(got, home) {
		t.Errorf("LOCALAPPDATA is %q, want a folder in %q", got, home)
	}
}

// inside reports whether path is dir or a folder in it.
func inside(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// A test's folders go after what was set up once the first was made, as
// t.TempDir's do: a shell started in the second is closed first.
func TestDirsGoLast(t *testing.T) {
	var second string
	t.Run("a test", func(t *testing.T) {
		first := Dir(t)
		t.Cleanup(func() {
			for _, dir := range []string{first, second} {
				if _, err := os.Stat(dir); err != nil {
					t.Errorf("gone before what was set up after the first: %v", err)
				}
			}
		})
		second = Dir(t)
		if first == second {
			t.Errorf("both are %q", first)
		}
	})
	if _, err := os.Stat(filepath.Dir(second)); !os.IsNotExist(err) {
		t.Errorf("it is left behind: %v", err)
	}
}
