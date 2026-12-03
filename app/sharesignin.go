package app

import (
	"errors"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/serve"
)

// rememberClient keeps the key of c, a client of a share the user has
// just let in, as a known person named name: kakel's People, which are
// the keys in authorized_keys. It returns the name the key is listed
// by. A client that came by a link and handed over no key of its own
// has nothing to remember it by.
//
// Until shares are saved (#223) the people in authorized_keys are the
// ones remote access lets in to everything, so what offers this has to
// say so.
func (a *app) rememberClient(c *serve.Client, name string) (string, error) {
	key := c.Key()
	if key == nil {
		return "", errors.New("it came by a link, and has no key of its own to remember it by")
	}
	_, at, err := a.servePaths()
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	if name = strings.Join(strings.Fields(serve.Line(name)), " "); name != "" {
		line += " " + name
	}
	listed, err := serve.Allow(at, line)
	if err != nil {
		return "", err
	}
	a.applyAllowed()
	return listed, nil
}

// goingSaid is what this kakel says of a window that sent it away on
// purpose, by the reason it gave, and "" for none it knows.
func goingSaid(why string) string {
	switch why {
	case serve.GoingStopped:
		return "Remote access was turned off there."
	case serve.GoingKicked:
		return "It disconnected this kakel."
	case serve.GoingRefused:
		return "It said no to this kakel."
	case serve.GoingUnanswered:
		return "Nobody there answered in time."
	case serve.GoingReplaced:
		return "This kakel connected to it again, from elsewhere."
	}
	return ""
}
