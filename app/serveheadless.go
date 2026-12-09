package app

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// serveAsAsked turns Everything on as kakel -serve asks: through the relay, on a port too where -port names one, with
// the keys -allow names let in. With no key let in yet it hands out a one-time claim. It prints how to connect.
func (a *app) serveAsAsked() error {
	o := a.opts.serve
	_, allowedAt, err := a.servePaths()
	if err != nil {
		return err
	}
	for _, path := range strings.Split(o.allow, ",") {
		if path = strings.TrimSpace(path); path == "" {
			continue
		}
		if err := allowKeyFile(allowedAt, path); err != nil {
			return fmt.Errorf("-allow %s: %w", path, err)
		}
	}
	in := StartServing{Port: strconv.Itoa(o.port), Anywhere: true, NoPort: o.port == 0}
	switch {
	case o.relay != "":
		in.Relay, in.Pick = true, RelayPick{URL: o.relay}
	case a.settings != nil:
		if r, ok := a.settings.DefaultRelay(); ok {
			in.Relay, in.Pick = true, RelayPick{ID: r.ID}
		}
	}
	if !in.Relay && in.NoPort {
		return errors.New("kakel -serve needs a relay: give -relay with the relay's URL, or -port to listen on a port")
	}
	allowed, err := serve.LoadAllowed(allowedAt)
	if err != nil {
		return err
	}
	if allowed.Len() == 0 {
		if !in.Relay {
			return fmt.Errorf("no key may connect yet: give -allow with the .pub file of the machine you will"+
				" connect from, or serve through a relay for a one-time code. Keys are kept in %s", allowedAt)
		}
		a.serving.claim = relay.NewClaim()
	}
	if err := a.startServing(in); err != nil {
		a.serving.claim = ""
		return err
	}
	a.sayServed()
	return nil
}

// allowKeyFile lets the key in the .pub file at path connect, kept in the allowed keys at allowedAt; a key let in
// already is left as it is.
func allowKeyFile(allowedAt, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	key, _, err := serve.ParseKey(string(raw))
	if err != nil {
		return err
	}
	have, err := serve.LoadAllowed(allowedAt)
	if err != nil {
		return err
	}
	if name, ok := have.Who(key); ok {
		log.Printf("the key in %s may connect already, as %s", path, name)
		return nil
	}
	name, err := serve.Allow(allowedAt, string(raw))
	if err != nil {
		return err
	}
	log.Printf("the key in %s may connect now, as %s", path, name)
	return nil
}

// claimedBy keeps the key of the kakel that used the one-time claim in the allowed keys at allowedAt, and returns
// its name; it is serve.Config.Claimed.
func (a *app) claimedBy(allowedAt string) func(ssh.PublicKey) (string, error) {
	return func(key ssh.PublicKey) (string, error) {
		line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " claimed " + time.Now().Format(time.DateOnly)
		name, err := serve.Allow(allowedAt, line)
		if err != nil {
			return "", err
		}
		log.Printf("%s used the one-time code and may connect from now on; the code lets nobody else in", name)
		a.events <- func() {
			a.serving.claim = ""
			a.showServing()
		}
		return name, nil
	}
}

// sayServed prints how to connect to Everything: the link and the code on the relay, with the one-time claim while
// no key may connect, the port, and the host key's fingerprint.
func (a *app) sayServed() {
	out := a.out
	if out == nil {
		out = os.Stdout
	}
	srv := a.serving.server
	if srv == nil {
		return
	}
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format, args...) }
	p("kakel is serving %s.\n", settings.EverythingName)
	if rl := a.serving.relay; rl != nil {
		l := relay.Link{Relay: rl.Relay(), Code: rl.Code(), Claim: a.serving.claim}
		p("  Link:      %s\n", l.WithClaim())
		p("  Code:      %s, on the relay at %s\n", l.CodeClaim(), l.Relay.Host())
	}
	if addr := srv.Addr(); addr != "" {
		p("  Address:   %s\n", addr)
	}
	p("  Host key:  %s\n", serve.Fingerprint(srv.HostKey()))
	if a.serving.claim != "" {
		p("No key may connect yet. The first kakel to connect with this link, or the code, may connect from then on.\n")
		p("The code then lets nobody else in. Paste the link into Connect to Another kakel.\n")
	}
}
