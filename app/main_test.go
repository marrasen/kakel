package app

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/internal/unhurried"
)

// The tests run in a home of their own, so a test that writes a
// setting, a key or a skill writes it there. They copy to and paste
// from a clipboard of their own, so the user's stays as it was. The
// shells they start find testAnswerVar set; see saysAnswer. A join is
// asked about often, as many tests begin with one or two. A hub's port
// is one testport gives, as in the tests that start a server again on
// its port.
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
	// Well under the ten a second that a hub lets one kakel ask for: more, and
	// where the other takes some seconds to join, letting it in is refused.
	joinAskEvery = 200 * time.Millisecond
	unhurried.Off = true
	pickHubPort = testHubPort
	// The tests from before the step Computers add phones that open the
	// programs alone, as phones did then. Those of kakel on the phone
	// start with what Add a phone starts with (phoneUseKakel).
	phoneUseStart = func() phoneUse { return phoneUse{kind: NetUseNone, pin: true} }
	testhome.Main(m)
}

// testHubPort is a hub's port in the tests: one testport gives, which a
// test in another process on this computer is never given too, as a hub
// keeps its port and starts on it again. Where testport has none to give,
// as the system's own range starts too low, it is picked as kakel does.
func testHubPort() (int, error) {
	p, err := testport.Pick("udp")
	if errors.Is(err, testport.ErrTooFew) {
		return pickFreeHubPort()
	}
	return p, err
}
