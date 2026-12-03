//go:build !unix && !windows

package jail

import (
	"io/fs"
	"os"
)

// links is how many names the open file f has: one, on a system that
// does not say.
func links(*os.File, fs.FileInfo) uint64 { return 1 }
