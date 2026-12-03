package app

import (
	"testing"

	"github.com/marrasen/kakel/serve"
)

// Every reason a window sends a kakel away on purpose is said in words.
func TestEveryGoingIsSaid(t *testing.T) {
	for _, why := range []string{serve.GoingStopped, serve.GoingKicked, serve.GoingRefused, serve.GoingUnanswered, serve.GoingReplaced} {
		if goingSaid(why) == "" {
			t.Errorf("%q is not said", why)
		}
	}
	if goingSaid("") != "" || goingSaid("something new") != "" {
		t.Error("a reason not known is said")
	}
}
