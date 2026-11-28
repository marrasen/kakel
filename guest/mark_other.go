//go:build !windows

package guest

import "os"

// markFromWeb does nothing: only Windows marks a file as come from the
// internet, for its own warning as the file is opened.
func markFromWeb(*os.File) error { return nil }
