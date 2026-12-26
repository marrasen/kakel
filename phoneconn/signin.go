package phoneconn

import (
	"errors"
	"strings"

	"github.com/marrasen/kakel/serve"
)

// Signing in to a computer (review/phone-kakel-plan.md, "What passes between
// the page, the hub and a computer"): the browser's key, and then, where the
// computer wants it, one secret, the PIN or the pairing secret. The computer
// says which, and why it refused one, in words serve has for both ends. This
// file is the one place that reads them.
//
// The computer's door (#596) isn't merged yet: until it is, a computer asks
// for no secret, and a key it refuses is taken for one it doesn't know.

// asked is what a computer asked for after the browser's key.
type asked struct {
	// pair asks for the pairing secret, and else the PIN, with tries
	// wrong PINs left before a wait, -1 where it didn't say.
	pair  bool
	tries int
}

// refusal is what a computer said as it refused the sign-in.
type refusal struct {
	kind Kind
	// tries is, for AsksPIN, how many wrong PINs are left; wait is, for
	// Wait, the seconds until a PIN may be tried.
	tries, wait int
}

// signIn has cfg answer what the computer asks for after the key with give,
// which is the secret to give, or false to give none: the sign-in then
// fails, and counts no wrong try.
func signIn(cfg *serve.DialConfig, give func(asked) (string, bool)) {
	// No computer asks for a secret before the door (#596).
	_ = cfg
	_ = give
}

// refusedBy is what the computer said as it refused the sign-in that failed
// with err, false where it said nothing: the failure is then the
// connection's.
func refusedBy(err error) (refusal, bool) {
	// Before the door (#596), a kakel that doesn't know the key says only
	// that it refused it.
	if err != nil && strings.Contains(err.Error(), "unable to authenticate") {
		return refusal{kind: Unpaired}, true
	}
	var gone *serve.GoneError
	if errors.As(err, &gone) {
		return refusal{kind: NotAllowed}, true
	}
	return refusal{}, false
}
