//go:build !windows

package newfile

import "os"

// readOpen is os.ReadFile: elsewhere than on Windows a file read never
// holds up its replacing, nor the other way round.
func readOpen(path string) ([]byte, error) { return os.ReadFile(path) }

// renameOver is os.Rename, which replaces what is at to whether it is open
// or not.
func renameOver(from, to string) error { return os.Rename(from, to) }
