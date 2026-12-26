// Package longtest keeps the tests that take half a minute or more out
// of the runs somebody waits for: a push, a pull request, go test ./...
// They run each night, and before a release, which set KAKEL_LONG. By
// hand:
//
//	KAKEL_LONG=1 go test ./netmember -run TestNothingIsLostToCutOffs
//
// A test belongs here when its time is what it tests: a load kept up, a
// slow line, something to measure. One that only waits for a timer is
// better run on testing/synctest's clock.
package longtest

import (
	"os"
	"testing"
)

// Only skips the test unless the long ones are asked for. why says what
// takes its time.
func Only(t testing.TB, why string) {
	t.Helper()
	if os.Getenv("KAKEL_LONG") == "" {
		t.Skip("set KAKEL_LONG=1 to run it: " + why)
	}
}
