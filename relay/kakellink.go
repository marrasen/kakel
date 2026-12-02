package relay

import (
	"errors"
	"net/url"
	"strings"
)

// KakelScheme is the scheme of a link that opens kakel installed on the
// machine, which kakel registers as it installs: kakel://join?link=….
const KakelScheme = "kakel"

// kakelJoin is the host of a kakel link that joins a share.
const kakelJoin = "join"

// errNotKakelLink says a link is no kakel link to join a share with. It
// says nothing of the link.
var errNotKakelLink = errors.New("not a kakel link to a shared window")

// KakelLink is the link that opens the share l in kakel installed where
// it is opened, the secret in it as in l: kakel://join?link=<l whole,
// percent-encoded>. Every character of l but letters, digits and - . _ ~
// is encoded, so the link has no quote, space or # of its own.
func KakelLink(l ShareLink) string {
	return KakelScheme + "://" + kakelJoin + "?" + url.Values{"link": {l.String()}}.Encode()
}

// ParseKakelLink reads a link KakelLink wrote, and is the share link in
// it. It takes kakel://join with one link and nothing else: no user,
// port, path, fragment or other part of the query. The share link in it
// has to be one ParseShareLink reads, with a secret. The error says
// nothing of s.
func ParseKakelLink(s string) (ShareLink, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != KakelScheme || u.User != nil || !strings.EqualFold(u.Host, kakelJoin) ||
		(u.Path != "" && u.Path != "/") || u.Fragment != "" || u.RawFragment != "" || u.Opaque != "" {
		return ShareLink{}, errNotKakelLink
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) != 1 || len(q["link"]) != 1 {
		return ShareLink{}, errNotKakelLink
	}
	l, err := ParseShareLink(q["link"][0])
	if err != nil || l.Secret == "" {
		return ShareLink{}, errNotKakelLink
	}
	return l, nil
}
