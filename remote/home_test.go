package remote

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/marrasen/kakel/internal/testhome"
)

// The tests run in a home of their own, so a test that writes where the
// user's files go writes there. On a Windows test machine its SFTP
// server is a Windows one, so the administrators' authorized_keys is
// written too: into that home, never the machine's own.
func TestMain(m *testing.M) {
	adminsAuthKeys = func(string) string {
		return sftpPath(filepath.Join(testhome.Made(), "administrators_authorized_keys"))
	}
	testhome.Main(m)
}

// ownAdmins gives t an administrators' authorized_keys of its own, and
// returns its path on disk.
func ownAdmins(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "administrators_authorized_keys")
	old := adminsAuthKeys
	adminsAuthKeys = func(string) string { return sftpPath(file) }
	t.Cleanup(func() { adminsAuthKeys = old })
	return file
}

// sftpPath is the path p on this computer as its SFTP server names it:
// p itself, or on Windows /C:/Users/..., with the drive.
func sftpPath(p string) string {
	if runtime.GOOS == "windows" {
		return "/" + filepath.ToSlash(p)
	}
	return p
}

// onWindows is how many files a write changes on this computer's SFTP
// server for one on a Unix one: on Windows the administrators' file is
// written as well.
func onWindows(n int) int {
	if runtime.GOOS == "windows" {
		return 2 * n
	}
	return n
}
