//go:build unix

package testport

import (
	"os"
	"testing"
)

// The folder of the locks is made this user's alone, and one an earlier
// kakel made open to all is closed.
func TestTheFolderIsTheUsersAlone(t *testing.T) {
	dir := inDir(t)
	UDP(t)
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the folder is %v, %v, want 0700", fi.Mode(), err)
	}
	dir = inDir(t)
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	UDP(t)
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the folder open to all is %v, %v, want 0700", fi.Mode(), err)
	}
}

// A folder that isn't one, as a link to another's, is said and not used.
func TestALinkInPlaceOfTheFolderIsSaid(t *testing.T) {
	dir := inDir(t)
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Pick("udp"); err == nil {
		t.Fatal("a link in place of the folder was used")
	}
}
