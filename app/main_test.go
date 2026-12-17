package app

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
)

// The tests run in a home of their own, so a test that writes a
// setting, a key or a skill writes it there. They copy to and paste
// from a clipboard of their own, so the user's stays as it was. The
// shells they start find testAnswerVar set; see saysAnswer. A join is
// asked about often, as many tests begin with one or two.
func TestMain(m *testing.M) {
	onAClipboardOfTheirOwn()
	// No test reaches the user's own SSH agent: a test that wants one
	// starts its own and says where. CI has none either.
	if err := os.Unsetenv("SSH_AUTH_SOCK"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Setenv(testAnswerVar, testAnswer); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	joinAskEvery = 20 * time.Millisecond
	testhome.Main(m)
}
