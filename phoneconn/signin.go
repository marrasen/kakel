package phoneconn

import (
	"errors"
	"fmt"

	"github.com/marrasen/kakel/serve"
)

// Signing in to a computer (review/phone-kakel-plan.md, "What passes between
// the page, the hub and a computer"): the browser's key, and then, where the
// computer wants it, one secret, the PIN or the pairing secret. The computer
// says which, and why it refused one, in serve's words (serve.PhoneSays).
// This file is the one place that reads them.
//
// A sign-in isn't held open while the person types: the computer has only a
// few places for sign-ins part way through, and each times out. So the page
// answers the PIN with "" first, which tries none and is refused with the
// tries left. It asks the person, and signs in again with what they typed.

// Pairing is a sign-in too (review/phone-kakel-plan.md, "Pairing"): a key the
// computer doesn't know, while the phone is being paired there, is asked for
// the secret from the code's address, and where a PIN is to be chosen, for
// the PIN with it. The page gives the secret alone first: a right one is
// refused as pair-pin, which counts nothing, and the person chooses the PIN
// only then, once the code is known to be good. A wrong one is refused as
// unpaired, and is given that computer no more.

// asked is what a computer asked for after the browser's key.
type asked struct {
	// pair asks for the pairing secret, and choose for a PIN chosen with
	// it; else the PIN, with tries wrong PINs left before the lock.
	pair, choose bool
	tries        int
}

// refusal is what a computer said as it refused the sign-in.
type refusal struct {
	kind Kind
	// tries is, for AsksPIN and Wait, how many wrong PINs are left before
	// the lock; wait is, for Wait, the seconds until a PIN may be tried.
	tries, wait int
	// wrong says the secret given was wrong: a PIN, or the pairing secret.
	wrong bool
	// counted says, for Wait, that the PIN given was tried, and wrong: the
	// wait came with it. Else it wasn't tried.
	counted bool
}

// errNoSecret ends a sign-in where the computer asks for the pairing
// secret and the page has none: nothing is tried.
var errNoSecret = errors.New("the page has no pairing secret to give")

// signIn has cfg answer what the computer asks for after the key with give,
// which is the secret to give, "" for none. No PIN answers "", which tries
// none; no pairing secret answers nothing, and the sign-in fails. But a
// browser paired already is asked for the secret and a PIN chosen too,
// while a pairing step is open at the computer: with no secret, the page
// answers as if asked for the PIN, as the plan says.
func signIn(cfg *serve.DialConfig, give func(asked) string) {
	cfg.Phone = func(ask serve.PhoneSays) (string, error) {
		switch ask.Word {
		case serve.PhonePIN:
			return give(asked{tries: ask.N}), nil
		case serve.PhonePair, serve.PhonePairPIN:
			choose := ask.Word == serve.PhonePairPIN
			if s := give(asked{pair: true, choose: choose}); s != "" {
				return s, nil
			}
			if choose {
				return give(asked{}), nil
			}
			return "", errNoSecret
		}
		return "", fmt.Errorf("it asks for %q, which this page doesn't know", ask.Word)
	}
}

// refusedBy is what the computer said as it refused the sign-in that failed
// with err, false where it said nothing: the failure is then the
// connection's.
func refusedBy(err error) (refusal, bool) {
	if r, ok := errors.AsType[*serve.PhoneRefusedError](err); ok {
		switch r.Says.Word {
		case serve.PhonePIN:
			if r.Says.Wait > 0 {
				return refusal{kind: Wait, tries: r.Says.N, wait: r.Says.Wait, counted: true}, true
			}
			return refusal{kind: AsksPIN, tries: r.Says.N}, true
		case serve.PhoneWait:
			return refusal{kind: Wait, tries: r.Says.N, wait: r.Says.Wait}, true
		case serve.PhoneLocked:
			return refusal{kind: Locked}, true
		case serve.PhonePairPIN:
			return refusal{kind: ChoosePIN}, true
		case serve.PhoneFailed:
			return refusal{kind: Failed}, true
		}
		// unpaired, pair (an empty answer, which the page never gives), and
		// any word a newer computer has.
		return refusal{kind: Unpaired}, true
	}
	if _, ok := errors.AsType[*serve.GoneError](err); ok {
		return refusal{kind: NotAllowed}, true
	}
	return refusal{}, false
}
