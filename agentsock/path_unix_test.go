//go:build !windows

package agentsock

import (
	"strings"
	"testing"
)

// The socket for one kakel's shells is never too long for a socket, and
// two kakels' never share one.
func TestPathFromFitsASocket(t *testing.T) {
	quick(t)
	for _, private := range []string{"/home/me/.config/kakel/private", "/home/me/" + strings.Repeat("x", 80)} {
		a, b := PathFrom(private, "dev1"), PathFrom(private, "dev2")
		if len(a) > longestPath || len(b) > longestPath {
			t.Errorf("for %s: %s is too long for a socket", private, a)
		}
		if a == b || a == Path(private) {
			t.Errorf("for %s: %s, %s and %s are not apart", private, a, b, Path(private))
		}
	}
}
