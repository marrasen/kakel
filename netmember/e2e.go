//go:build e2e

package netmember

import (
	"sync/atomic"
	"time"
)

// E2ELater is how far ahead of the computer's clock the count of a
// phone's wrong PINs runs, in a build for the end-to-end tests: it moves on
// with the clock of kakel's page (app/e2ephones.go, page-later), as the
// goal of "kakel on the phone" moves both. A release is never built with
// the tag.
var E2ELater atomic.Int64

func init() {
	pinNow = func() time.Time { return Now().Add(time.Duration(E2ELater.Load())) }
}
