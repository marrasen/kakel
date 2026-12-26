//go:build unix

package testport

import (
	"fmt"
	"os"
	"syscall"
)

// ownDir makes the folder of the locks, this user's alone, and fails where
// it is another's or others may write in it: they could hold every lock,
// or put a file of their own in place of one.
func ownDir() error {
	if err := os.Mkdir(lockDir, 0o700); err != nil && !os.IsExist(err) {
		return fmt.Errorf("make the folder of the test ports' locks: %w", err)
	}
	fi, err := os.Lstat(lockDir)
	if err != nil {
		return fmt.Errorf("the folder of the test ports' locks: %w", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	switch {
	case !fi.IsDir():
		return fmt.Errorf("%s, where the test ports' locks are kept, isn't a folder: remove it", lockDir)
	case !ok || int(st.Uid) != os.Getuid():
		return fmt.Errorf("%s, where the test ports' locks are kept, is another user's: remove it, or set TMPDIR to a folder of your own", lockDir)
	case fi.Mode().Perm()&0o077 != 0:
		// Made by an earlier kakel, open to all.
		if err := os.Chmod(lockDir, 0o700); err != nil {
			return fmt.Errorf("make %s, where the test ports' locks are kept, yours alone: %w", lockDir, err)
		}
	}
	return nil
}
