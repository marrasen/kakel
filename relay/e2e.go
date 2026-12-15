//go:build e2e && !js

package relay

import (
	"os"
	"path/filepath"
)

// A relay built with the tag e2e plays a compromised relay while the
// file E2ECarryAll is in its -dir: it carries every phone's connection
// to the kakel mapped there, whether or not the map names it to carry
// it. So the end-to-end tests forge the knocks a compromised relay
// would make, and see the kakel refuse them (its check 2). A release is
// never built with the tag.

// E2ECarryAll is the file in a relay's -dir that has it skip its own
// check of an address's Via.
const E2ECarryAll = "e2e-carry-all"

func init() {
	carryAll = func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, E2ECarryAll))
		return err == nil
	}
}
