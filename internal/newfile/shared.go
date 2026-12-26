package newfile

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// A file that another process has open can't be replaced on Windows, nor
// opened in the moment it is replaced: "being used by another process", or
// access denied. Another kakel reading it does that, and so does whatever
// scans new files. Each refusal passes in a moment, so what reads or
// replaces a file another process may have open tries again, for about a
// second, before it says what went wrong. Elsewhere the first try is the
// one that counts.

// Tries are the waits before each try of a file another process may have
// open: about a second in all.
var Tries = []time.Duration{0, 5 * time.Millisecond, 20 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond}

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

// readFile is os.ReadFile, and rename os.Rename: a test makes them fail as
// Windows does.
var (
	readFile = os.ReadFile
	rename   = os.Rename
)
