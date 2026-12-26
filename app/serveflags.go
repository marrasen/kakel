package app

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// serveOptions are the command line's options for kakel -serve.
type serveOptions struct {
	// on says kakel runs as a service with no window, on gunim's headless driver.
	on bool
	// relay is the relay to serve through, as a URL with its secret; "" for the default relay in the settings.
	relay string
	// port is the port to listen on as well, 0 for none.
	port int
	// allow are .pub files whose keys may connect, comma separated, added to those allowed already.
	allow string
	// install writes a systemd user unit that runs kakel -serve, and exits.
	install bool
	// offers are the ports this kakel offers its network, each
	// -offer-port as given, as 'T3 Code=127.0.0.1:3773', one to a line:
	// kept as text so the options can be compared. Given or not, they
	// are the whole list: a kakel -serve started with none offers none.
	offers string
	// show are the machines to show to the kakels of the network, comma separated: saved ones by name, or
	// addresses as [user@]host[:port], saved first. Given or not, they are the whole list.
	show string
	// home says every known network this computer is on is home: your kakels on it reach this one directly.
	home bool
	// uses are the ports of other kakels to turn on here, each -use-port as given, as 'nas/T3 Code', one to a
	// line. Given or not, they are the whole list.
	uses string
	// hubAt is the hub's new address given by hand, host or host:port, "" for none (-hub-at), and hubAtSet
	// says -hub-at was given, empty too.
	hubAt    string
	hubAtSet bool
	// hub is the UDP port of the hub this kakel runs (-hub), 0 for none;
	// hubName its public names, comma separated (-hub-name); hubTCP says
	// it also listens on TCP, at the same port (-hub-tcp).
	hub     int
	hubName string
	hubTCP  bool
}

// hubHosts are the public names -hub-name gives, each checked as it was
// read.
func (s *serveOptions) hubHosts() []string {
	var out []string
	for h := range strings.SplitSeq(s.hubName, ",") {
		if h = strings.TrimSpace(h); h != "" && network.CheckHubHost(h) == nil && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// ports are the ports -offer-port names, each checked as it was read.
func (s *serveOptions) ports() []netmember.Port {
	var out []netmember.Port
	for line := range strings.SplitSeq(s.offers, "\n") {
		if p, err := netmember.ParseOffer(line); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// portUse is a port of another kakel -use-port turns on: the kakel's
// name, and the port's.
type portUse struct{ kakel, name string }

// parseUse reads a port as -use-port takes it: 'nas/T3 Code'.
func parseUse(v string) (kakel, name string, err error) {
	if strings.Contains(v, "\n") {
		return "", "", errors.New("a port's name is one line")
	}
	kakel, name, ok := strings.Cut(v, "/")
	kakel, name = strings.TrimSpace(kakel), strings.TrimSpace(name)
	if !ok || kakel == "" || name == "" {
		return "", "", fmt.Errorf("%q: give the kakel's name, a slash, and the port's name, as 'nas/T3 Code'", v)
	}
	return kakel, name, nil
}

// used are the ports -use-port names.
func (s *serveOptions) used() []portUse {
	var out []portUse
	for line := range strings.SplitSeq(s.uses, "\n") {
		if k, n, err := parseUse(line); err == nil {
			out = append(out, portUse{k, n})
		}
	}
	return out
}

// flags adds the options to fs.
func (s *serveOptions) flags(fs *flag.FlagSet) {
	fs.BoolVar(&s.on, "serve", false,
		"run as a service on a server with no screen: no window, Everything on through the relay;"+
			" prints the link to connect with. In a network of kakels it needs no -relay or -port:"+
			" your computers reach it through the network's hubs, and directly at home")
	fs.StringVar(&s.relay, "relay", "", "with -serve, the relay to serve through; the default relay when empty")
	fs.IntVar(&s.port, "port", 0, "with -serve, listen on this port too, on every network")
	fs.StringVar(&s.allow, "allow", "", "with -serve, let the keys in these .pub files connect, comma separated")
	fs.BoolVar(&s.install, "install", false,
		"with -serve, write a systemd user unit that runs kakel -serve with the other options given, and exit")
	fs.Func("offer-port", "with -serve, offer a port to the kakels of the network, as 'T3 Code=127.0.0.1:3773',"+
		" or 'LAN=socks' for a SOCKS proxy; give it again for each port",
		func(v string) error {
			if v == "" {
				// Given empty, it takes away those of an install before.
				return nil
			}
			if strings.Contains(v, "\n") {
				return errors.New("a port's name is one line")
			}
			if _, err := netmember.ParseOffer(v); err != nil {
				return err
			}
			if s.offers != "" {
				s.offers += "\n"
			}
			s.offers += v
			return nil
		})
	fs.BoolVar(&s.home, "home", false,
		"with -serve in a network, take each network this computer is on as home, as Settings › Network › Direct at home"+
			" does: your computers on the same LAN reach it directly, without the hub. A start without -home"+
			" takes away the marks -home made; marks made in Settings stay, and -home leaves a network"+
			" Settings marked not home as it is")
	fs.Func("use-port", "with -serve in a network, turn on a port another kakel offers, as 'nas/T3 Code': the kakel's name,"+
		" a slash, and the port's name. It listens here as it does there, and opens at each start;"+
		" give it again for each port. Given or not, it is the whole list of the ports -use-port turned on:"+
		" one it turned on and no longer names is turned off. Ports turned on in Settings are never touched",
		func(v string) error {
			if v == "" {
				return nil
			}
			if _, _, err := parseUse(v); err != nil {
				return err
			}
			if s.uses != "" {
				s.uses += "\n"
			}
			s.uses += v
			return nil
		})
	fs.Func("hub-at",
		"with -serve in a network, the hub's new address, as 203.0.113.7 or home.example.net:51820: tried beside the"+
			" addresses the network has for it, when its address changed and this kakel is elsewhere. A wrong one does no"+
			" harm, as the hub's certificate decides. It is kept until -hub-at= takes it away",
		func(v string) error { s.hubAt, s.hubAtSet = v, true; return nil })
	fs.IntVar(&s.hub, "hub", 0,
		"with -serve, run your network's hub on this UDP port, as 24873: your computers and phones meet through it, and"+
			" need no TCP port. Forward the port on the router to this computer. With no network yet, it prints one line,"+
			" kakelhub1., to paste into kakel on a laptop or desktop: Create a network, or Add a hub. That claims it,"+
			" and makes this kakel one of yours")
	fs.StringVar(&s.hubName, "hub-name", "",
		"with -hub, the hub's public names or addresses, comma separated, as home.example.net: your computers elsewhere"+
			" reach it there. Claiming the hub puts them in the network")
	fs.BoolVar(&s.hubTCP, "hub-tcp", false,
		"with -hub, also listen on TCP at the hub's port, for kakels on networks that block UDP")
	fs.StringVar(&s.show, "show", "",
		"with -serve in a network, show these machines to your other computers, comma separated: saved ones by name,"+
			" or [user@]host[:port], saved first; they reach each through this kakel and sign in with their own keys."+
			" Given or not, it is the whole list: a machine it no longer names stops being shown")
}

// check refuses the options that only go with -serve given without it.
func (s *serveOptions) check(fs *flag.FlagSet) error {
	if s.on {
		if s.port < 0 || s.port > 65535 {
			return errors.New("-port: a port is a number from 1 to 65535, or 0 for none")
		}
		if err := netmember.CheckPorts(s.ports()); err != nil {
			return fmt.Errorf("-offer-port: %w", err)
		}
		if s.hub < 0 || s.hub > 65535 {
			return errors.New("-hub: a port is a number from 1 to 65535")
		}
		var err error
		fs.Visit(func(f *flag.Flag) {
			switch {
			case err != nil:
			case f.Name == "hub" && s.hub == 0 && s.install:
				// The service is to run no hub any more (withoutHub).
			case f.Name == "hub" && s.hub == 0:
				err = errors.New("-hub: 0 is no port: give one from 1 to 65535, as 24873, or leave -hub out to run no hub")
			case (f.Name == "hub-name" || f.Name == "hub-tcp") && s.hub == 0:
				err = errors.New("-" + f.Name + " goes with -hub")
			}
		})
		if err != nil {
			return err
		}
		for h := range strings.SplitSeq(s.hubName, ",") {
			if h = strings.TrimSpace(h); h == "" {
				continue
			}
			if strings.Contains(h, ":") && net.ParseIP(h) == nil {
				return fmt.Errorf("-hub-name %s: give the name alone; the hub's port is -hub", h)
			}
			if err := network.CheckHubHost(h); err != nil {
				return fmt.Errorf("-hub-name: %w", err)
			}
		}
		if len(s.hubHosts()) > network.MostHubHosts {
			return fmt.Errorf("-hub-name: at most %d", network.MostHubHosts)
		}
		if at := strings.TrimSpace(s.hubAt); at != "" {
			host := at
			if h, _, err := net.SplitHostPort(at); err == nil {
				host = h
			}
			if err := network.CheckHubHost(host); err != nil {
				return fmt.Errorf("-hub-at: %w", err)
			}
		}
		return nil
	}
	var err error
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "relay", "port", "allow", "install", "offer-port", "show", "home", "use-port", "hub-at", "hub", "hub-name", "hub-tcp":
			if err == nil {
				err = errors.New("-" + f.Name + " goes with -serve")
			}
		}
	})
	return err
}

// Serves reports whether kakel runs as a service with no window, for kakel -serve.
func (o Options) Serves() bool { return o.serve.on }

// InstallsService reports whether kakel only writes the systemd unit for kakel -serve, with -serve -install.
func (o Options) InstallsService() bool { return o.serve.on && o.serve.install }

// ServeAsked reports whether args ask for kakel -serve, before they are read: such a kakel has no screen, so no
// installer window opens for it.
func ServeAsked(args []string) bool {
	// The last one counts, as it does when the options are read
	asked := false
	for _, a := range args {
		if a == "--" {
			break
		}
		name, value, eq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "serve" {
			continue
		}
		on, err := strconv.ParseBool(value)
		asked = !eq || err == nil && on
	}
	return asked
}
