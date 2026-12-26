//go:build !js

package relay

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"time"

	"golang.org/x/net/proxy"

	"github.com/marrasen/kakel/network"
)

// The race of a hub's ways (review/network-from-nothing-plan.md, "Which
// way first"): UDP, to each of the hub's addresses at once, and TCP
// TCPAfter later when the relay also has it. The first whose certificate
// is right wins: a mere connect doesn't count, as a stranger's computer
// at the same private address would win. What won last goes first. A
// proxy is never used for UDP, which it can't carry.

// raceTLS is the dial of a client whose hub also has TCP: it returns a
// connection whose TLS handshake passed, over whichever way won.
func (c *NetworkClient) raceTLS(way *HubWay, pool *HubPool, cfg *tls.Config, lane hubLane) func(ctx context.Context, network, addr string) (net.Conn, error) {
	var tcpAt func(ctx context.Context, addr string) (net.Conn, error)
	udp := func(ctx context.Context, addr string) (net.Conn, error) {
		return dialVerified(ctx, func(ctx context.Context, _, _ string) (net.Conn, error) {
			return pool.dial(ctx, way, c.Pin, c.Key, lane)
		}, cfg, c.Verified, "tcp", addr)
	}
	tcp := func(ctx context.Context, addr string) (net.Conn, error) {
		if network.MadeUp(addr) {
			// A hub that also listens on TCP, at its public names.
			if len(way.TCPAt) == 0 {
				return nil, ErrMadeUpAddress
			}
			var errs []error
			for _, at := range way.TCPAt {
				if network.MadeUp(at) {
					continue
				}
				conn, err := tcpAt(ctx, at)
				if err == nil {
					return conn, nil
				}
				errs = append(errs, err)
				if ctx.Err() != nil {
					break
				}
			}
			if len(errs) == 0 {
				return nil, ErrMadeUpAddress
			}
			return nil, errors.Join(errs...)
		}
		return tcpAt(ctx, addr)
	}
	tcpAt = func(ctx context.Context, addr string) (net.Conn, error) {
		base := c.Dial
		if base == nil {
			nd := &net.Dialer{Timeout: dialWithin, KeepAlive: 30 * time.Second}
			base = nd.DialContext
		}
		// Each step forward is told, as net/http tells it of a dial of
		// its own, so the turns don't cut a slow way off as silent.
		dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := base(ctx, network, addr)
			if t := httptrace.ContextClientTrace(ctx); err == nil && t != nil && t.ConnectDone != nil {
				t.ConnectDone(network, addr, nil)
			}
			return conn, err
		}
		if c.Proxy != nil {
			pu, err := c.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: addr}, Header: http.Header{}})
			if err != nil {
				return nil, err
			}
			if pu != nil {
				// Through the proxy: what the relay is told of the ends is
				// the proxy's, so it isn't.
				return dialVerified(ctx, func(ctx context.Context, network, addr string) (net.Conn, error) {
					return dialProxy(ctx, pu, dial, addr)
				}, cfg, nil, "tcp", addr)
			}
		}
		return dialVerified(ctx, dial, cfg, c.Verified, "tcp", addr)
	}
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		first, second := udp, tcp
		firstName, secondName := "udp", "tcp"
		after := TCPAfter
		switch {
		case way.TCPLast:
			after = TCPLastAfter
		case way.TCPFirst:
			first, second, firstName, secondName = tcp, udp, "tcp", "udp"
		}
		conn, name, err := race(ctx, addr, after, wayTry{firstName, first}, wayTry{secondName, second})
		if err == nil && way.Won != nil {
			way.Won(name)
		}
		return conn, err
	}
}

// wayTry is one way of a race.
type wayTry struct {
	name string
	dial func(ctx context.Context, addr string) (net.Conn, error)
}

// race tries first, and second after, or at once when first fails; the
// first connection made wins, and one made after is closed. Both failing
// says why each did.
func race(ctx context.Context, addr string, after time.Duration, first, second wayTry) (net.Conn, string, error) {
	type made struct {
		c    net.Conn
		name string
		err  error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	got := make(chan made, 2)
	try := func(w wayTry) {
		go func() {
			c, err := w.dial(ctx, addr)
			got <- made{c, w.name, err}
		}()
	}
	try(first)
	wait := time.NewTimer(after)
	defer wait.Stop()
	started, over := 1, 0
	var errs []error
	for {
		select {
		case <-wait.C:
			if started == 1 {
				started++
				try(second)
			}
		case m := <-got:
			over++
			if m.err == nil {
				if started > over {
					cancel()
					go func() {
						if late := <-got; late.err == nil {
							_ = late.c.Close()
						}
					}()
				}
				return m.c, m.name, nil
			}
			errs = append(errs, fmt.Errorf("over %s: %w", wayWords(m.name), m.err))
			if over == 2 {
				return nil, "", errors.Join(errs...)
			}
			if started == 1 {
				started++
				try(second)
			}
		}
	}
}

// wayWords names a way in an error.
func wayWords(name string) string {
	if name == "udp" {
		return "UDP"
	}
	return "TCP"
}

// dialProxy reaches addr through the proxy at pu: CONNECT for an HTTP or
// HTTPS proxy, or SOCKS5.
func dialProxy(ctx context.Context, pu *url.URL, dial func(ctx context.Context, network, addr string) (net.Conn, error), addr string) (net.Conn, error) {
	at := pu.Host
	if pu.Port() == "" {
		port := "80"
		switch pu.Scheme {
		case "https":
			port = "443"
		case "socks5":
			port = "1080"
		}
		at = net.JoinHostPort(pu.Hostname(), port)
	}
	if pu.Scheme == "socks5" {
		var auth *proxy.Auth
		if pu.User != nil {
			pass, _ := pu.User.Password()
			auth = &proxy.Auth{User: pu.User.Username(), Password: pass}
		}
		d, err := proxy.SOCKS5("tcp", at, auth, dialerFunc(dial))
		if err != nil {
			return nil, err
		}
		return d.(proxy.ContextDialer).DialContext(ctx, "tcp", addr)
	}
	raw, err := dial(ctx, "tcp", at)
	if err != nil {
		return nil, err
	}
	conn := raw
	if pu.Scheme == "https" {
		tc := tls.Client(raw, &tls.Config{ServerName: pu.Hostname(), MinVersion: tls.VersionTLS12})
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		conn = tc
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: addr}, Host: addr, Header: http.Header{}}
	if pu.User != nil {
		pass, _ := pu.User.Password()
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(pu.User.Username()+":"+pass)))
	}
	if err := req.Write(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusProxyAuthRequired {
		_ = conn.Close()
		return nil, errors.New("the proxy wants a user name and password: give them in its URL, as http://user:password@proxy:8080")
	}
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("the proxy said %s", resp.Status)
	}
	if br.Buffered() > 0 {
		_ = conn.Close()
		return nil, errors.New("the proxy said more than it should have")
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// dialerFunc is a dial as proxy.Dialer.
type dialerFunc func(ctx context.Context, network, addr string) (net.Conn, error)

func (f dialerFunc) Dial(network, addr string) (net.Conn, error) {
	return f(context.Background(), network, addr)
}

func (f dialerFunc) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return f(ctx, network, addr)
}
