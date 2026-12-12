//go:build !js

package relay

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/acme/autocert"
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
	netClaim := fs.Bool("network-claim", false,
		"print a new claim token for the network relay kept in -dir, and stop: the kakel making the network gives it"+
			" with its first roster. The one printed before stops working")
	fs.StringVar(&dir, "dir", dir, "where the relay keeps its secret, and its certificates with -domain;"+
		" a network relay's key, roster and records too")
	newSecret := fs.Bool("new-secret", false, "make a new secret: the URL printed before stops working")
	unsigned := fs.Bool("allow-unsigned", false,
		"take a web client no kakel release has signed: anyone with the relay's URL can then put a page of their own on its domain")
	trust := fs.String("trust-proxy", "127.0.0.1,::1",
		"the proxies whose X-Forwarded-For says where a caller is: addresses and networks with commas, as 10.0.0.2 or 10.0.0.0/8, or none."+
			" Nobody else's is believed")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(out, "kakel -relay joins kakels sharing through it and the kakels connecting to them, with no window of its own.")
		_, _ = fmt.Fprintln(out, "It also serves windows shared with a link to their guests' browsers. A proxy in front of it has to pass on")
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
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if *netClaim {
		token, err := NewNetworkClaim(dir)
		if err != nil {
			return fmt.Errorf("kakel -relay -network-claim: %w", err)
		}
		printClaim(out, token)
		return nil
	}
	logger := log.New(out, "", log.LstdFlags)
	stopped := make(chan error, 2)
	if *netListen != "" {
		ns, err := startNetwork(*netListen, dir, out, logger, stopped)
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

// startNetwork starts the network relay kept in dir on addr, says where
// it listens and its fingerprint on out, and sends on stopped why it
// stopped.
func startNetwork(addr, dir string, out io.Writer, logger *log.Logger, stopped chan<- error) (*NetworkServer, error) {
	ns, err := NewNetworkServer(dir)
	if err != nil {
		return nil, fmt.Errorf("kakel -relay: the network relay: %w", err)
	}
	ns.Log = logger.Printf
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		_ = ns.Close()
		return nil, fmt.Errorf("kakel -relay: listen on %s: %w", addr, err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_, _ = fmt.Fprintf(out, "kakel network relay: TLS on %s, port %d, for your kakels only\n", ln.Addr(), port)
	_, _ = fmt.Fprintf(out, "kakel network relay: its fingerprint is %s\n", Fingerprint(ns.Pin()))
	if !ns.Owned() {
		token, err := NewNetworkClaim(dir)
		if err != nil {
			_ = ln.Close()
			_ = ns.Close()
			return nil, fmt.Errorf("kakel -relay: the network relay: %w", err)
		}
		printClaim(out, token)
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
func printClaim(out io.Writer, token string) {
	_, _ = fmt.Fprintf(out, "kakel network relay: it belongs to no network yet. Its claim token is:\n\n    %s\n\n", token)
	_, _ = fmt.Fprintln(out, "kakel network relay: give it when making the network. It works once,"+
		" and each start or kakel -relay -network-claim makes a new one")
}
