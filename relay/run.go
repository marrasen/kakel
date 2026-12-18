//go:build !js

package relay

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/marrasen/kakel/network"
)

// SecretFile is the file a relay keeps its secret in, in kakel's
// private directory.
const SecretFile = "relay_secret"

// Asked reports whether the command line asks for a relay: -relay
// first, before anything else, so it is told apart before any window
// or installer is thought of.
func Asked(args []string) bool {
	return len(args) > 0 && (args[0] == "-relay" || args[0] == "--relay")
}

// Main runs a relay as the command line asks, with no window, until ctx
// ends. dir is where its secret and certificates are kept. What it does
// is said on out.
func Main(ctx context.Context, args []string, dir string, out io.Writer) error {
	fs := flag.NewFlagSet("kakel -relay", flag.ContinueOnError)
	fs.SetOutput(out)
	listen := fs.String("listen", "",
		"address to listen on: 127.0.0.1:8080 for plain HTTP behind a proxy that does HTTPS (the default),"+
			" :443 with -domain")
	domain := fs.String("domain", "",
		"the relay's domain name: HTTPS with a certificate from Let's Encrypt, which needs port 80 and this port reachable")
	httpAt := fs.String("http", ":80", "with -domain, where Let's Encrypt checks the domain is this machine's")
	netListen := fs.String("network-listen", "",
		"also run a network relay for your own kakels on this address, as :7443: TLS with its own key, kept in -dir,"+
			" answering only the kakels in the network's roster. With no -listen and no -domain it runs alone")
	wgListen := fs.String("wireguard-listen", "",
		"with -network-listen, also run WireGuard for phones on this UDP address, as :51820 (0.0.0.0 and :: listen on IPv4 and IPv6 alike; name one address to listen there only): its key is kept in -dir,"+
			" and its peers are the phones in the network's roster. Runs as a normal user, needing no root")
	hubQUIC := fs.Bool("network-quic", true,
		"with -wireguard-listen, also let your kakels in on that UDP port, over QUIC, so they need no TCP port: on by default."+
			" It asks for the door key kept in "+DoorKeyFile+" in -dir, or the network's once the roster names it,"+
			" before it answers anybody. -network-quic=false turns it off")
	hubHosts := fs.String("network-host", "",
		"with -wireguard-listen, the relay's public names or addresses, comma separated, as home.example.net:"+
			" an admin kakel puts them in the roster, so kakels elsewhere reach it over UDP. Without it, the admin kakel uses the name it reaches the relay by over TCP")
	netClaim := fs.Bool("network-claim", false,
		"print a new claim token for the network relay kept in -dir, and stop: the kakel making the network gives it"+
			" with its first roster. The one printed before stops working")
	install := fs.Bool("install", false,
		"write a systemd unit that runs the relay with these options, and stop. Linux only")
	system := fs.Bool("system", false, "with -install, a unit for the whole machine in "+systemUnitDir+
		", written with sudo, rather than the user's own; it runs as the user who ran sudo")
	unitName := fs.String("name", UnitName, "with -install, the unit's name: another one runs a second relay beside the first")
	check := fs.String("check", "",
		"check from outside the network relay at this host:port, and stop: whether its port is reachable,"+
			" whether its fingerprint is -fingerprint, and whether it waits for its claim token")
	fingerprint := fs.String("fingerprint", "", "with -check, the fingerprint the network relay printed, as SHA256:…")
	fs.StringVar(&dir, "dir", dir, "where the relay keeps its secret, and its certificates with -domain;"+
		" a network relay's key, roster and records too")
	newSecret := fs.Bool("new-secret", false, "make a new secret: the URL printed before stops working")
	unsigned := fs.Bool("allow-unsigned", false,
		"take a web client no kakel release has signed: anyone with the relay's URL can then put a page of their own on its domain")
	trust := fs.String("trust-proxy", "127.0.0.1,::1",
		"the proxies whose X-Forwarded-For says where a caller is: addresses and networks with commas, as 10.0.0.2 or 10.0.0.0/8, or none."+
			" Nobody else's is believed")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(out, "kakel -relay runs a relay, with no window of its own. It is one of two kinds, or both at once:")
		_, _ = fmt.Fprintln(out, "")
		_, _ = fmt.Fprintln(out, "  A network relay, with -network-listen: it joins the kakels of your own network, and only them, over TLS")
		_, _ = fmt.Fprintln(out, "  with its own key. With no -listen and no -domain it runs alone.")
		_, _ = fmt.Fprintln(out, "  A public relay, with -listen or -domain, or with no -network-listen: it joins kakels sharing through it")
		_, _ = fmt.Fprintln(out, "  and the kakels connecting to them by link and code.")
		_, _ = fmt.Fprintln(out, "")
		_, _ = fmt.Fprintln(out, "The public relay also serves windows shared with a link to their guests' browsers. A proxy in front of it has to pass on")
		_, _ = fmt.Fprintln(out, "WebSockets and the Host header, and add X-Forwarded-For. A proxy on another machine is named with")
		_, _ = fmt.Fprintln(out, "-trust-proxy; otherwise everyone behind it has an address the relay cannot tell, and they share what the relay")
		_, _ = fmt.Fprintln(out, "allows one address.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("kakel -relay: %q is not something it takes", fs.Arg(0))
	}
	if err := onlyWith(fs, *install, *check != "", *domain != "", *netListen != "", *wgListen != ""); err != nil {
		return err
	}
	proxies, err := ParseProxies(*trust)
	if err != nil {
		return fmt.Errorf("kakel -relay: -trust-proxy: %w", err)
	}
	public := *listen != "" || *domain != "" || *netListen == ""
	if *listen == "" {
		*listen = "127.0.0.1:8080"
		if *domain != "" {
			*listen = ":443"
		}
	}
	if *check != "" {
		if *install || *netClaim {
			return errors.New("kakel -relay -check checks a relay, and does nothing else")
		}
		return checkRelay(ctx, out, *check, *fingerprint)
	}
	if *install {
		dirGiven := false
		fs.Visit(func(f *flag.Flag) { dirGiven = dirGiven || f.Name == "dir" })
		return installUnit(out, args, dir, *unitName, *system, dirGiven, *netClaim || *newSecret)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	hosts, err := relayHosts(*hubHosts)
	if err != nil {
		return err
	}
	if *netClaim {
		token, err := NewNetworkClaim(dir)
		if err != nil {
			return fmt.Errorf("kakel -relay -network-claim: %w", err)
		}
		printClaim(out, token)
		if *wgListen == "" || !*hubQUIC {
			_, _ = fmt.Fprintln(out, "kakel network relay: give -network-listen, -wireguard-listen and -network-host too, as the relay runs with them,"+
				" and it prints the whole kakel-claim line to paste")
			return nil
		}
		line, err := claimLineFor(dir, *netListen, *wgListen, hosts, token)
		if err != nil {
			return fmt.Errorf("kakel -relay -network-claim: %w", err)
		}
		printClaimLine(out, line)
		return nil
	}
	logger := log.New(out, "", log.LstdFlags)
	stopped := make(chan error, 2)
	if *netListen != "" {
		ns, err := startNetwork(*netListen, *wgListen, *hubQUIC, hosts, dir, out, logger, stopped)
		if err != nil {
			return err
		}
		defer func() { _ = ns.Close() }()
	}
	if !public {
		select {
		case err := <-stopped:
			return err
		case <-ctx.Done():
			return nil
		}
	}
	secret, err := keptSecret(filepath.Join(dir, SecretFile), *newSecret)
	if err != nil {
		return err
	}
	s := NewServer(secret)
	s.Log = logger.Printf
	s.SetProxies(proxies)
	s.AllowUnsigned = *unsigned
	if *unsigned {
		logger.Print("kakel relay: WARNING: -allow-unsigned is on. This relay takes ANY web client, signed or not:" +
			" anyone with its URL can put a page of their own on its domain")
	}
	// The shares there were when it stopped come back to it, and their
	// guests may be here first.
	s.settled = time.Now().Add(graceFor)

	// IdleTimeout too: a caller turned away could otherwise hold its
	// connection open, saying nothing, for as long as it liked. How long
	// a request and its answer may take is the relay's own to say, door
	// by door: see holdToTime.
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute,
		MaxHeaderBytes: 64 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("kakel -relay: listen on %s: %w", *listen, err)
	}
	where := "https://" + *domain
	if *domain == "" {
		where = "https://<the name your proxy answers to>"
		_, _ = fmt.Fprintf(out, "kakel relay: plain HTTP on %s, for a proxy doing HTTPS in front of it\n", ln.Addr())
	} else {
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(*domain),
			Cache:      autocert.DirCache(filepath.Join(dir, "relay-certs")),
		}
		srv.TLSConfig = &tls.Config{GetCertificate: m.GetCertificate, NextProtos: []string{"http/1.1", "acme-tls/1"}, MinVersion: tls.VersionTLS12}
		ln = tls.NewListener(ln, srv.TLSConfig)
		challenge := &http.Server{Addr: *httpAt, Handler: m.HTTPHandler(nil), ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout: time.Minute}
		go func() {
			if err := challenge.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Printf("kakel relay: Let's Encrypt cannot check the domain on %s: %v", *httpAt, err)
			}
		}()
		defer func() { _ = challenge.Close() }()
		_, _ = fmt.Fprintf(out, "kakel relay: HTTPS on %s for %s\n", ln.Addr(), *domain)
	}
	_, _ = fmt.Fprintf(out, "kakel relay: its URL is %s%s%s\n", where, secretPath, secret)

	go func() { stopped <- srv.Serve(ln) }()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Neither closes the WebSockets handed over; the process ending
	// does, which is what comes next.
	_ = srv.Shutdown(sctx)
	_ = srv.Close()
	return nil
}

// onlyWith refuses an option given that goes only with another not
// given, as kakel -serve does: kakel -relay -name foo with no -install
// would start a relay in the foreground, not write a unit.
func onlyWith(fs *flag.FlagSet, install, check, domain, network, wireguard bool) error {
	var err error
	fs.Visit(func(f *flag.Flag) {
		with, given := "", true
		switch f.Name {
		case "system", "name":
			with, given = "-install", install
		case "fingerprint":
			with, given = "-check", check
		case "http":
			with, given = "-domain", domain
		case "wireguard-listen":
			with, given = "-network-listen", network
		case "network-quic", "network-host":
			with, given = "-wireguard-listen", wireguard
			if f.Name == "network-quic" && f.Value.String() == "false" {
				given = true
			}
		}
		if !given && err == nil {
			err = fmt.Errorf("kakel -relay: -%s goes with %s", f.Name, with)
		}
	})
	return err
}

// keptSecret is the secret kept at path, made and kept there the first
// time, or again when fresh.
func keptSecret(path string, fresh bool) (string, error) {
	if !fresh {
		b, err := os.ReadFile(path)
		if err == nil && len(strings.TrimSpace(string(b))) >= 16 {
			return strings.TrimSpace(string(b)), nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	secret := NewSecret()
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("keep the relay's secret: %w", err)
	}
	return secret, nil
}

// startNetwork starts the network relay kept in dir on addr, and its
// WireGuard on wgAddr when that is given, with QUIC beside it when quic
// says so, says where they listen and the
// fingerprint on out, and sends on stopped why it stopped.
func startNetwork(addr, wgAddr string, quic bool, hosts []string, dir string, out io.Writer, logger *log.Logger, stopped chan<- error) (*NetworkServer, error) {
	ns, err := NewNetworkServer(dir)
	if err != nil {
		return nil, fmt.Errorf("kakel -relay: the network relay: %w", err)
	}
	ns.SetLog(logger.Printf)
	ns.SetHubHosts(hosts)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		_ = ns.Close()
		return nil, fmt.Errorf("kakel -relay: listen on %s: %w", addr, err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_, _ = fmt.Fprintf(out, "kakel network relay: TLS on %s, port %d, for your kakels only\n", ln.Addr(), port)
	_, _ = fmt.Fprintf(out, "kakel network relay: its fingerprint is %s\n", Fingerprint(ns.Pin()))
	var hubBound netip.AddrPort
	if wgAddr != "" {
		var door []byte
		bound, err := netip.AddrPort{}, error(nil)
		if quic {
			if door, err = keptDoorKey(dir); err == nil {
				bound, err = ns.StartHub(wgAddr, door)
			}
		} else {
			bound, err = ns.StartWireGuard(wgAddr)
		}
		if err != nil {
			logger.Printf("kakel network relay: WireGuard: %v", err)
			_ = ln.Close()
			_ = ns.Close()
			return nil, fmt.Errorf("kakel -relay: -wireguard-listen: %w", err)
		}
		key, _ := ns.WireGuardKey()
		_, _ = fmt.Fprintf(out, "kakel network relay: WireGuard for phones on UDP %s, port %d, its public key %s\n",
			bound, bound.Port(), base64.StdEncoding.EncodeToString(key[:]))
		hubBound = bound
		if quic && !ns.Owned() {
			_, _ = fmt.Fprintf(out, "kakel network relay: QUIC for your kakels on UDP %s, port %d, its door key %s\n",
				bound, bound.Port(), base64.StdEncoding.EncodeToString(ns.DoorKey()))
		} else if quic {
			// Claimed, the key isn't printed into the journal at each
			// start: the owner finds it in its file.
			_, _ = fmt.Fprintf(out, "kakel network relay: QUIC for your kakels on UDP %s, port %d, its door key kept in %s\n",
				bound, bound.Port(), filepath.Join(dir, DoorKeyFile))
		}
	}
	if !ns.Owned() {
		token, err := NewNetworkClaim(dir)
		if err != nil {
			_ = ln.Close()
			_ = ns.Close()
			return nil, fmt.Errorf("kakel -relay: the network relay: %w", err)
		}
		printClaim(out, token)
		if quic && wgAddr != "" {
			printClaimLine(out, ClaimLine{
				UDP: lanAddrs(net.UDPAddrFromAddrPort(hubBound)), TCP: lanAddrs(ln.Addr()), Hosts: hosts, Port: int(hubBound.Port()),
				Pin: ns.Pin(), Door: ns.DoorKey(), Token: token,
			})
		}
	}
	go func() {
		if err := ns.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			stopped <- fmt.Errorf("kakel -relay: the network relay: %w", err)
		}
	}()
	return ns, nil
}

// printClaim says the claim token a network relay with no network waits
// for, and what it is for.
// relayHosts reads -network-host: names or addresses, comma separated.
func relayHosts(given string) ([]string, error) {
	var hosts []string
	for h := range strings.SplitSeq(given, ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if err := network.CheckHubHost(h); err != nil {
			return nil, fmt.Errorf("kakel -relay: -network-host: %w", err)
		}
		hosts = append(hosts, h)
	}
	if len(hosts) > network.MostHubHosts {
		return nil, fmt.Errorf("kakel -relay: -network-host: at most %d", network.MostHubHosts)
	}
	return hosts, nil
}

// claimLineFor is the claim line of the relay kept in dir, run with TCP
// at tcp and WireGuard and QUIC at udp, for kakel -relay -network-claim,
// which listens on neither: its fingerprint and door key are read from
// dir, and the addresses from the flags, as a start would bind them.
func claimLineFor(dir, tcp, udp string, hosts []string, token string) (ClaimLine, error) {
	_, pin, err := networkCert(networkKeyPath(dir))
	if err != nil {
		return ClaimLine{}, err
	}
	door, err := keptDoorKey(dir)
	if err != nil {
		return ClaimLine{}, err
	}
	ua, err := net.ResolveUDPAddr("udp", udp)
	if err != nil || ua.Port == 0 {
		return ClaimLine{}, fmt.Errorf("-wireguard-listen %q: give the port the relay runs with, as :51820", udp)
	}
	l := ClaimLine{UDP: lanAddrs(ua), Hosts: hosts, Port: ua.Port, Pin: pin, Door: door, Token: token}
	if ta, err := net.ResolveTCPAddr("tcp", tcp); err == nil && ta.Port != 0 {
		l.TCP = lanAddrs(ta)
	}
	return l, nil
}

func printClaim(out io.Writer, token string) {
	_, _ = fmt.Fprintf(out, "kakel network relay: it belongs to no network yet. Its claim token is:\n\n    %s\n\n", token)
	_, _ = fmt.Fprintln(out, "kakel network relay: give it when making the network. It works once,"+
		" and each start or kakel -relay -network-claim makes a new one")
}

// checkRelay runs kakel -relay -check on addr, with the fingerprint
// given, and says what it found on out. A relay a kakel cannot use is an
// error, so a script can tell.
func checkRelay(ctx context.Context, out io.Writer, addr, fingerprint string) error {
	var pin []byte
	if fingerprint != "" {
		var err error
		if pin, err = ParseFingerprint(fingerprint); err != nil {
			return fmt.Errorf("kakel -relay -check: -fingerprint: %w", err)
		}
	}
	r := CheckNetworkRelay(ctx, addr, pin)
	_, _ = fmt.Fprintln(out, r.Say(addr))
	if r.State == CheckPortOpen || r.State.Fine() {
		return nil
	}
	return fmt.Errorf("kakel -relay -check: no relay a kakel can use at %s", addr)
}

// executable is the program a unit runs. A test sets another.
var executable = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// installUnit writes the unit that runs the relay with args, less what
// only -install takes. dirGiven says -dir was on the command line; once
// says it was asked for something a unit must not do at every start.
func installUnit(out io.Writer, args []string, dir, name string, system, dirGiven, once bool) error {
	if once {
		return errors.New("kakel -relay -install: -network-claim and -new-secret are done once, by hand, not at every start")
	}
	name = strings.TrimSuffix(name, ".service")
	if name == "" || strings.ContainsAny(name, "/\\ ") {
		return fmt.Errorf("kakel -relay -install: %q is not a unit name", name)
	}
	user := ""
	if system {
		user = os.Getenv("SUDO_USER")
		switch {
		case !dirGiven && user != "":
			return errors.New("kakel -relay -install -system: give -dir, the folder the relay keeps its files in:" +
				" under sudo, kakel's own folder would be root's")
		case !dirGiven:
			return errors.New("kakel -relay -install -system: give -dir, the folder the relay keeps its files in:" +
				" with no sudo to say whose, the unit runs as root, and kakel's own folder may be one root cannot keep")
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	return writeUnit(out, unitInstall{name: name, system: system, user: user, exe: exe, args: unitArgs(args, abs)})
}
