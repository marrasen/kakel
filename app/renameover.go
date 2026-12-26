package app

import (
	"os"
	"runtime"
	"time"
)

// renameOverFor is how long renameOver keeps trying on Windows.
const renameOverFor = 2 * time.Second

// renameOver moves the file from into the place of to, replacing it. On
// Windows a file another program has open, for a moment, cannot be
// replaced: a virus scanner, the search indexer, or another part of
// kakel reading it. The move fails then with "Access is denied", so it
// is tried again for up to renameOverFor before the error is given.
func renameOver(from, to string) error {
	err := os.Rename(from, to)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	wait := 5 * time.Millisecond
	for end := time.Now().Add(renameOverFor); time.Now().Before(end); {
		time.Sleep(wait)
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		wait = min(2*wait, 100*time.Millisecond)
	}
	return err
}
