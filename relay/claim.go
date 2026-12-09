package relay

import (
	"crypto/rand"
	"errors"
	"strings"
)

// claimLen is how many characters a one-time claim has: 60 bits, from the same characters as a code.
const claimLen = 12

// claimMark is what comes between a code and a claim, in a link and in the code a user types.
const claimMark = "+"

// NewClaim makes a one-time claim, as XXXX-XXXX-XXXX: a served kakel with no key let in yet lets the first kakel
// that signs in with it in, and keeps its key.
func NewClaim() string {
	var b [claimLen]byte
	_, _ = rand.Read(b[:])
	for i := range b {
		b[i] = codeChars[int(b[i])%len(codeChars)]
	}
	return string(b[:4]) + "-" + string(b[4:8]) + "-" + string(b[8:])
}

// ParseCodeClaim reads a code as ParseCode does, with a one-time claim after a plus where there is one.
func ParseCodeClaim(s string) (code, claim string, err error) {
	s, after, found := strings.Cut(s, claimMark)
	if code, err = ParseCode(s); err != nil {
		return "", "", err
	}
	if !found {
		return code, "", nil
	}
	if claim, err = parseClaim(after); err != nil {
		return "", "", err
	}
	return code, claim, nil
}

// parseClaim reads a claim as typed, as ParseCode reads a code.
func parseClaim(s string) (string, error) {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case ' ', '-', '\t':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if !strings.ContainsRune(codeChars, r) || b.Len() == claimLen {
			return "", errNotClaim
		}
		b.WriteRune(r)
	}
	c := b.String()
	if len(c) != claimLen {
		return "", errNotClaim
	}
	return c[:4] + "-" + c[4:8] + "-" + c[8:], nil
}

// errNotClaim says what follows a code's plus is not a one-time claim. It does not repeat it: it is a secret.
var errNotClaim = errors.New("what follows the + is not a one-time code: one is twelve letters and digits, as XXXX-XXXX-XXXX")
