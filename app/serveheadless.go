package app

import (
	"errors"
	"fmt"
	"io"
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
	if a.opts.networkJoin != "" {
		if err := a.joinNetworkHeadless(a.opts.networkJoin); err != nil {
			return err
		}
	}
	if err := a.serveHub(); err != nil {
		return err
	}
	// Shown once the network is read: a joining kakel waits to be
	// approved first.
	a.showAsAsked(o.show, time.Now())
	_, allowedAt, err := a.servePaths()
	if err != nil {
		return err
	}
	if err := allowKeyFiles(allowedAt, o.allow); err != nil {
		return err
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
	if !in.Relay && in.NoPort && a.net.m != nil {
		// In a network, or joining one: the kakels reach it through the
		// network relay, and no other way in is needed. Joining, it
		// serves once it is approved.
		if !a.netServes() {
			a.net.serveWhenIn = true
			return nil
		}
		return a.serveNetworkOnly()
	}
	if !in.Relay && in.NoPort && o.hub != 0 {
		// Its hub waits to be claimed, which makes this kakel one of
		// yours: it serves its network then.
		a.net.serveWhenIn = true
		return nil
	}
	if !in.Relay && in.NoPort {
		return errors.New("kakel -serve needs a relay: give -relay with the relay's URL, -port to listen on a port, or -hub to run your network's hub")
	}
	allowed, err := serve.LoadAllowed(allowedAt)
	if err != nil {
		return err
	}
	// The kakels of its network are let in by the roster.
	allowed = allowed.Plus(a.netAllowed())
	claim := ""
	if allowed.Len() == 0 {
		if !in.Relay {
			return fmt.Errorf("no key may connect yet: give -allow with the .pub file of the machine you will"+
				" connect from, or serve through a relay for a one-time code. Keys are kept in %s", allowedAt)
		}
		claim = relay.NewClaim()
	}
	a.serving.claim = claim
	if err := a.startServing(in); err != nil {
		return err
	}
	if a.stopWith != nil {
		// Not served as it should be: said rather than the link
		return a.stopWith
	}
	return a.sayServed(claim)
}

// serveNetworkOnly turns Everything on for the kakels of the network
// alone, as kakel -serve does in a network with no relay or port named:
// the roster lets them in, with no key to add first.
func (a *app) serveNetworkOnly() error {
	if err := a.startServing(StartServing{NoPort: true}); err != nil {
		return err
	}
	if a.stopWith != nil {
		return a.stopWith
	}
	return a.sayServed("")
}

// allowKeyFiles lets the keys in the .pub files in list, split by commas, connect, kept in the allowed keys at
// allowedAt.
func allowKeyFiles(allowedAt, list string) error {
	for _, path := range strings.Split(list, ",") {
		if path = strings.TrimSpace(path); path == "" {
			continue
		}
		if err := allowKeyFile(allowedAt, path); err != nil {
			return fmt.Errorf("-allow %s: %w", path, err)
		}
	}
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
			// The claim is spent, and nobody may connect: kakel -serve ends, to be started again
			err = fmt.Errorf("keeping the key that used the one-time code: %w", err)
			log.Print(err)
			a.events <- func() { a.stopWith = fmt.Errorf("kakel -serve: %w", err) }
			return "", err
		}
		log.Printf("%s used the one-time code and may connect from now on; the code lets nobody else in", name)
		a.events <- a.showServing
		return name, nil
	}
}

// claimWasted ends kakel -serve once wrong tries have spent the one-time code, as nobody may connect: started again,
// it prints a new one.
func (a *app) claimWasted() {
	err := errors.New("kakel -serve: wrong tries used up the one-time code, and no key may connect; start kakel -serve" +
		" again for a new code")
	log.Print(err)
	a.events <- func() { a.stopWith = err }
}

// sayServed prints how to connect to Everything: the link and the code on the relay, with claim, the one-time claim,
// where there is one, the port, and the host key's fingerprint.
func (a *app) sayServed(claim string) error {
	out := a.out
	if out == nil {
		out = os.Stdout
	}
	srv := a.serving.server
	if srv == nil {
		return fmt.Errorf("%s is not on", settings.EverythingName)
	}
	var b strings.Builder
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format, args...) }
	p("kakel is serving %s.\n", settings.EverythingName)
	if rl := a.serving.relay; rl != nil {
		l := relay.Link{Relay: rl.Relay(), Code: rl.Code(), Claim: claim}
		p("  Link:      %s\n", l.WithClaim())
		p("  Code:      %s, on the relay at %s\n", l.CodeClaim(), l.Relay.Host())
	}
	if addr := srv.Addr(); addr != "" {
		p("  Address:   %s\n", addr)
	}
	p("  Host key:  %s\n", serve.Fingerprint(srv.HostKey()))
	if a.net.way != nil {
		p("  Network:   %s, to its laptops and desktops, as %s\n", netName(a.net.info), a.net.info.DeviceName)
		if own := a.net.ports.own.Load(); own != nil {
			for _, q := range *own {
				p("  Offers:    %s, at %s\n", q.Name, q.Where())
			}
		}
	}
	if claim != "" {
		p("No key may connect yet. The first kakel to connect with this link, or the code, may connect from then on.\n")
		p("The code then lets nobody else in. Paste the link into Connect to Another kakel.\n")
	}
	_, err := io.WriteString(out, b.String())
	return err
}
