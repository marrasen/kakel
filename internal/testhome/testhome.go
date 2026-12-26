// Package testhome gives tests a home folder of their own.
//
// A test that writes where the user's files go writes into the real
// ones unless the home is moved first. Each system finds that home
// through other variables: HOME on Unix, USERPROFILE on Windows, and
// XDG_CONFIG_HOME, APPDATA and LOCALAPPDATA for settings. Setting HOME
// alone moves nothing on Windows. So every helper here points all of
// them at one temp folder at once.
package testhome

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Vars are the variables that say where the user's own folders are.
// CLAUDE_CONFIG_DIR is among them, as an earlier kakel wrote its skill there.
var Vars = []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA", "CLAUDE_CONFIG_DIR"}

// made is the folder Main gave the package's tests.
var made string

// New points every home variable into a new temp folder for the rest
// of the test, and returns the folder.
func New(t testing.TB) string {
	t.Helper()
	home := Dir(t)
	At(t, home)
	return home
}

// roots holds the folder each running test's Dirs are in, by the test.
var roots sync.Map

// Dir is a temp folder, gone with the test, as t.TempDir's is: all of a
// test's are in one folder, which goes as what was set up after the first
// has been cleaned up, so a shell started in one is closed by then.
//
// It is for what may be written to a moment after that: by a program the
// test started, or a write begun as it ended, or a shell closing that
// still stands in it, which Windows won't have removed. t.TempDir gives up
// at once on a file that came meanwhile, and after two seconds on a folder
// in use, and fails the test. This one is tried for half a minute. The
// tests of app use it for every folder.
func Dir(t testing.TB) string {
	t.Helper()
	root, ok := roots.Load(t)
	if !ok {
		made, err := os.MkdirTemp("", "kakel-test-")
		if err != nil {
			t.Fatal(err)
		}
		roots.Store(t, made)
		t.Cleanup(func() {
			roots.Delete(t)
			err := os.RemoveAll(made)
			for end := time.Now().Add(30 * time.Second); err != nil && time.Now().Before(end); err = os.RemoveAll(made) {
				time.Sleep(20 * time.Millisecond)
			}
			if err != nil {
				t.Errorf("the test's folder is still in use 30 s after it: %v", err)
			}
		})
		root = made
	}
	dir, err := os.MkdirTemp(root.(string), "")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// At points every home variable into home for the rest of the test.
func At(t testing.TB, home string) {
	t.Helper()
	for name, dir := range dirs(home) {
		t.Setenv(name, dir)
	}
}

// Main runs a package's tests with every home variable pointing into a
// temp folder, so even a test that forgets New writes into that
// folder. Call it from TestMain.
func Main(m *testing.M) {
	home, err := os.MkdirTemp("", "kakel-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "testhome:", err)
		os.Exit(1)
	}
	for name, dir := range dirs(home) {
		if err := os.Setenv(name, dir); err != nil {
			fmt.Fprintln(os.Stderr, "testhome:", err)
			os.Exit(1)
		}
	}
	made = home
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

// Made is the folder Main gave the package's tests, and "" outside
// Main.
func Made() string { return made }

// dirs is what each home variable is set to for a home at home. The
// settings folders sit where each system keeps them under a home.
// CLAUDE_CONFIG_DIR is empty, which Claude Code and kakel read as
// ~/.claude.
func dirs(home string) map[string]string {
	return map[string]string{
		"HOME":              home,
		"USERPROFILE":       home,
		"XDG_CONFIG_HOME":   filepath.Join(home, ".config"),
		"APPDATA":           filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":      filepath.Join(home, "AppData", "Local"),
		"CLAUDE_CONFIG_DIR": "",
	}
}
