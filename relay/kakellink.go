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
var errNotKakelLink = errors.New("not a kakel link to a share")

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

// kakelNetwork is the host of a kakel link that joins this kakel to a
// network of the user's own kakels (kakel://network?…). kakel://join is
// a share link's.
const kakelNetwork = "network"

// networkLinkVersion is the version of kakel://network links this kakel
// writes and reads. A link of a higher version needs a newer kakel.
const networkLinkVersion = "1"

// Errors reading a kakel://network link. They say nothing of the link,
// which carries an invite's secret.
var (
	errNotNetworkLink = errors.New("not a kakel link to join a network")
	// ErrNewerLink says the link was written by a newer kakel, in a
	// form this one does not read.
	ErrNewerLink = errors.New("this link needs a newer kakel: update kakel, then open the link again")
)

// NetworkLink is an invite into a network, as a link: the invite's one
// line of text, and the network's name for the kakel joining to show.
type NetworkLink struct {
	Invite string
	Name   string
}

// String writes the link: kakel://network?v=1&invite=…&name=…, every
// character but letters, digits and - . _ ~ encoded.
func (l NetworkLink) String() string {
	q := url.Values{"v": {networkLinkVersion}, "invite": {l.Invite}}
	if l.Name != "" {
		q.Set("name", l.Name)
	}
	return KakelScheme + "://" + kakelNetwork + "?" + q.Encode()
}

// IsNetworkLink reports whether s is written as a kakel://network link,
// readable or not.
func IsNetworkLink(s string) bool {
	u, err := url.Parse(strings.Join(strings.Fields(s), ""))
	return err == nil && u.Scheme == KakelScheme && strings.EqualFold(u.Host, kakelNetwork)
}

// ParseNetworkLink reads a link NetworkLink wrote, also one broken over lines, as
// mail does with a long one. One of a version above this kakel's is ErrNewerLink. It
// does not read the invite in it: network.ParseInvite does.
func ParseNetworkLink(s string) (NetworkLink, error) {
	u, err := url.Parse(strings.Join(strings.Fields(s), ""))
	if err != nil || u.Scheme != KakelScheme || u.User != nil || !strings.EqualFold(u.Host, kakelNetwork) ||
		(u.Path != "" && u.Path != "/") || u.Fragment != "" || u.Opaque != "" {
		return NetworkLink{}, errNotNetworkLink
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["v"]) != 1 {
		return NetworkLink{}, errNotNetworkLink
	}
	if q.Get("v") != networkLinkVersion {
		return NetworkLink{}, ErrNewerLink
	}
	for k, vs := range q {
		if (k != "v" && k != "invite" && k != "name") || len(vs) != 1 {
			return NetworkLink{}, errNotNetworkLink
		}
	}
	l := NetworkLink{Invite: q.Get("invite"), Name: q.Get("name")}
	if l.Invite == "" || len(l.Name) > 200 {
		return NetworkLink{}, errNotNetworkLink
	}
	return l, nil
}
