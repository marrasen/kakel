package newfile

import (
	"errors"
	"io/fs"
	"slices"
	"time"
)

// A file that another process has open can't be replaced on Windows, nor
// opened in the moment it is replaced: "being used by another process", or
// access denied. Whatever scans new files does that, and so did another
// kakel reading it, until kakel read its files letting them be replaced
// (shared_windows.go). Each refusal passes in a moment, so what reads or
// replaces a file another process may have open tries again, for about a
// second, before it says what went wrong. Elsewhere the first try is the
// one that counts.

// Tries are the waits before each try of a file another process may have
// open: about a second in all, and never long between two, as what scans a
// file may open it again and again, and only the moments between let it go.
var Tries = append([]time.Duration{0, 5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond},
	slices.Repeat([]time.Duration{40 * time.Millisecond}, 24)...)

// Again runs do, and again after each of Tries while it fails: with
// anything but a file that isn't there, which waiting doesn't bring.
func Again(do func() error) (err error) {
	for _, wait := range Tries {
		time.Sleep(wait)
		if err = do(); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return err
}

// ReadShared reads the file at path, which another process may replace
// meanwhile, as Again tries it.
func ReadShared(path string) (b []byte, err error) {
	err = Again(func() error {
		var err error
		b, err = readFile(path)
		return err
	})
	return b, err
}

// Rename is os.Rename, as Again tries it: what is at to may be open
// elsewhere.
func Rename(from, to string) error {
	return Again(func() error { return rename(from, to) })
}

// ReadOnce is ReadShared with one try, and RenameOnce Rename with one: for a
// package that tries again itself, with a step its tests make fail.
func ReadOnce(path string) ([]byte, error) { return readOpen(path) }

// RenameOnce is Rename with one try, as ReadOnce.
func RenameOnce(from, to string) error { return renameOver(from, to) }

// readFile reads a file, and rename replaces one, without holding up or
// being held up by the other where that can be had (readOpen, renameOver).
// A test makes them fail as Windows does.
var (
	readFile = readOpen
	rename   = renameOver
)
