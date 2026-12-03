package guest

import (
	"os"
	"path/filepath"
	"testing"
)

// A file the guest writes has the Mark of the Web, so Windows warns
// before it runs, and Office opens it in Protected View. One of the
// host's the guest only reads has none.
func TestAFileTheGuestWritesIsMarkedAsFromTheWeb(t *testing.T) {
	f := newFolders(t)
	_, _, c := filesOn(t, f.share, FilesChange)
	if err := upload(c, "/setup.exe", "MZ"); err != nil {
		t.Fatal(err)
	}
	if _, err := readAll(c, "/a.txt"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(f.share, "setup.exe") + ":Zone.Identifier")
	if err != nil || string(got) != "[ZoneTransfer]\r\nZoneId=3\r\n" {
		t.Errorf("the guest's file is marked %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(f.share, "a.txt") + ":Zone.Identifier"); err == nil {
		t.Error("a file the guest only read was marked")
	}
}
