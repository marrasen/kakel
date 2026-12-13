//go:build !js

package relay

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"sync"
)

// PipeAsked reports whether the command line asks for a pipe to a
// window through a relay: -relay-pipe first.
func PipeAsked(args []string) bool {
	return len(args) > 0 && (args[0] == "-relay-pipe" || args[0] == "--relay-pipe")
}

// Pipe joins the window served through a relay that the command line's
// link names, and carries what comes in on in to it and what it says to
// out, until either end is done: a ProxyCommand for plain ssh, as in
//
//	ssh -o ProxyCommand="kakel -relay-pipe https://relay.example.com/k/…#XXXX-XXXX" -N -L 8080:intranet:80 kakel@desk
//
// The relay is reached through the proxy -proxy names, or else the one
// the system does.
func Pipe(ctx context.Context, args []string, in io.Reader, out io.Writer, says io.Writer) error {
	return PipeTo(ctx, args, in, out, says, nil)
}

// ByName reaches a kakel saved under name, for a pipe given a name in
// place of a link, through the relay d dials.
type ByName func(ctx context.Context, name string, d Dialer) (net.Conn, error)

// PipeTo is Pipe, and given a name in place of a link it reaches the
// kakel byName finds by that name, so ~/.ssh/config names it with no
// secret, as in
//
//	ProxyCommand kakel -relay-pipe nas
func PipeTo(ctx context.Context, args []string, in io.Reader, out io.Writer, says io.Writer, byName ByName) error {
	fs := flag.NewFlagSet("kakel -relay-pipe", flag.ContinueOnError)
	fs.SetOutput(says)
	proxy := fs.String("proxy", "", "the HTTP proxy to reach the relay through: a URL, or none; empty for the system's")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(says, "kakel -relay-pipe [-proxy URL] <relay URL>#<code> carries standard input and output to a kakel sharing through a relay, as an ssh ProxyCommand.")
		_, _ = fmt.Fprintln(says, "kakel -relay-pipe [-proxy URL] <name> does the same for a kakel saved in Machines that serves through a relay, or one of your network, by its name.")
		_, _ = fmt.Fprintln(says, "Machines comes first. A kakel of your network is reached through the network's relay only, never directly at home, and -proxy counts for it too.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("kakel -relay-pipe: give the relay's URL and the code, as https://relay.example.com/k/<secret>#XXXX-XXXX, or the name of a kakel")
	}
	pick, err := Proxy(*proxy)
	if err != nil {
		return fmt.Errorf("kakel -relay-pipe: %w", err)
	}
	var c net.Conn
	if arg := fs.Arg(0); !IsLink(arg) && byName != nil {
		c, err = byName(ctx, arg, Dialer{Proxy: pick})
	} else {
		var link Link
		if link, err = ParseLink(arg); err == nil {
			c, err = Join(ctx, link, Dialer{Proxy: pick})
		}
	}
	if err != nil {
		return fmt.Errorf("kakel -relay-pipe: %w", err)
	}
	var once sync.Once
	done := make(chan struct{})
	end := func() { once.Do(func() { _ = c.Close(); close(done) }) }
	go func() { _, _ = io.Copy(c, in); end() }()
	go func() { _, _ = io.Copy(out, c); end() }()
	select {
	case <-done:
	case <-ctx.Done():
		end()
	}
	return nil
}
