//go:build !js

package relay

import (
	"strings"
	"testing"

	"github.com/marrasen/gunim/install"
)

// testShare is a share link on a relay, with secret.
func testShare(t *testing.T, secret string) ShareLink {
	t.Helper()
	l, err := ParseShareLink("https://relay.example.com:8443/kakel/s/" + NewShareID() + "/")
	if err != nil {
		t.Fatal(err)
	}
	l.Secret = secret
	return l
}

// A kakel link holds the share link whole, and is read back as it was,
// even with a secret of characters that have to be encoded: a link has
// none of them as they are, so the system hands it on in one piece.
func TestAKakelLinkHoldsTheShareLink(t *testing.T) {
	for _, secret := range []string{
		"ABCD-EFGH-IJKL-MNOP",
		`a b+c/d=e&f#g%h?i"j'k<l>m\n^o{p}q|r` + "`s;t,u:v@w$x!y*z(é)",
	} {
		l := testShare(t, secret)
		at := KakelLink(l)
		if !strings.HasPrefix(at, "kakel://join?link=https%3A%2F%2Frelay.example.com") {
			t.Errorf("the link is %q", at)
		}
		if strings.ContainsAny(at[len("kakel:"):], ` "'<>\^{}|#`+"`") {
			t.Errorf("%q has characters a link never holds as they are", at)
		}
		got, err := ParseKakelLink(at)
		if err != nil {
			t.Fatalf("%q: %v", secret, err)
		}
		if got.String() != l.String() || got.Secret != secret || got.ID != l.ID {
			t.Errorf("read back as %q, secret %q", got.String(), got.Secret)
		}
		// As gunim hands it on, started by the system.
		a := install.App{Schemes: []install.Scheme{{Name: KakelScheme, Args: []string{"-join"}}}}
		if handed, ok := a.SchemeLink([]string{"-join", at}); !ok || handed != at {
			t.Errorf("gunim takes %q as %q, %v", at, handed, ok)
		}
	}
}

// A kakel link is read in any case of its scheme and host, and with a
// slash after the host, as a browser or the system may write it.
func TestAKakelLinkAsTheSystemWritesIt(t *testing.T) {
	l := testShare(t, "ABCD-EFGH")
	at := KakelLink(l)
	for _, s := range []string{
		strings.Replace(at, "kakel://join?", "KAKEL://JOIN?", 1),
		strings.Replace(at, "join?", "join/?", 1),
	} {
		if got, err := ParseKakelLink(s); err != nil || got.String() != l.String() {
			t.Errorf("%q: %v", s, err)
		}
	}
}

// Anything but kakel://join with one share link, its secret with it, is
// refused, in words that say nothing of it.
func TestOddKakelLinksAreRefused(t *testing.T) {
	l := testShare(t, "ABCD-EFGH")
	at := KakelLink(l)
	q := at[strings.Index(at, "?"):]
	bare := l
	bare.Secret = ""
	for _, s := range []string{
		"", "kakel:", "kakel://join", "kakel://join?link=", "kakel://join?link=x",
		"https://join" + q, "kakel://open" + q, "kakel://user@join" + q, "kakel://join:1" + q,
		"kakel://join/more" + q, at + "#frag", at + "&link=" + strings.TrimPrefix(q, "?link="), at + "&more=1",
		"kakel:join" + q, "kakel://join?link=%zz",
		KakelLink(bare),
		"kakel://join?link=" + strings.ReplaceAll(strings.TrimPrefix(q, "?link="), "%2Fs%2F", "%2Fk%2F"),
	} {
		_, err := ParseKakelLink(s)
		if err == nil {
			t.Errorf("%q is taken", s)
			continue
		}
		if strings.Contains(err.Error(), "ABCD") || strings.Contains(err.Error(), "example") {
			t.Errorf("%q: the error says what was given: %v", s, err)
		}
	}
}
