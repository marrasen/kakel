// Package wgphone stands in for a phone running the stock WireGuard app,
// for the tests of "Phones on your network" (review/phones-plan.md).
//
// It is fed the exact text a kakel's QR code holds, a wg-quick config,
// and brings up a WireGuard tunnel in user space: wireguard-go with
// gVisor's network stack in memory, so it needs no root and no network
// adapter. Its HTTP client, its dialler and its name lookups all go
// through the tunnel, as the phone's browser and Termux do.
//
// Only tests import it. It is not in the kakel binary.
package wgphone

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/internal/netstack"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

// Config is a phone's WireGuard config, as the QR code holds it.
type Config struct {
	// PrivateKey is the phone's key, and PublicKey the relay's.
	PrivateKey, PublicKey [32]byte
	// Address is the phone's own address in the tunnel.
	Address netip.Addr
	// DNS is the tunnel's name server, unset when the config names none
	// (names off).
	DNS netip.Addr
	// MTU is the tunnel's, 1420 when the config names none, as the
	// WireGuard app takes it.
	MTU int
	// Endpoint is where the relay is reached, as host:port, exactly as
	// the config says it.
	Endpoint string
	// AllowedIPs are the ranges that go through the tunnel.
	AllowedIPs []netip.Prefix
	// Keepalive is PersistentKeepalive, in seconds; 0 when unset.
	Keepalive int
}

// Parse reads a wg-quick config with one [Interface] and one [Peer], as
// the WireGuard app reads a scanned QR code.
//
// It is stricter than the app, on purpose: it refuses only what kakel
// must never send, so a test sees the codes drift from what the plan
// says they hold. The WireGuard app itself takes more: a PresharedKey,
// a ListenPort, comma lists in Address and DNS, and an Address without
// a /32. Parse refuses those as not kakel's, not because the app would.
func Parse(text string) (Config, error) {
	c := Config{MTU: 1420}
	var section string
	var priv, pub, addr, ep, allowed bool
	sc := bufio.NewScanner(strings.NewReader(text))
	for line := 1; sc.Scan(); line++ {
		s := strings.TrimSpace(sc.Text())
		if i := strings.IndexByte(s, '#'); i >= 0 {
			s = strings.TrimSpace(s[:i])
		}
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "[") {
			switch s {
			case "[Interface]", "[Peer]":
				if section == s || (section == "[Peer]" && s == "[Interface]") {
					return c, fmt.Errorf("line %d: %s again", line, s)
				}
				section = s
			default:
				return c, fmt.Errorf("line %d: no section %s", line, s)
			}
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		if !ok {
			return c, fmt.Errorf("line %d: %q is not key = value", line, s)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		var err error
		switch section + k {
		case "[Interface]PrivateKey":
			c.PrivateKey, err = key(v)
			priv = true
		case "[Interface]Address":
			// kakel sends one address with its /32; the app would take a
			// list, or a bare address.
			var p netip.Prefix
			if p, err = netip.ParsePrefix(v); err == nil {
				c.Address = p.Addr()
			}
			addr = true
		case "[Interface]DNS":
			// kakel sends one name server; the app would take a list.
			c.DNS, err = netip.ParseAddr(v)
		case "[Interface]MTU":
			c.MTU, err = strconv.Atoi(v)
		case "[Peer]PublicKey":
			c.PublicKey, err = key(v)
			pub = true
		case "[Peer]Endpoint":
			c.Endpoint = v
			_, _, err = net.SplitHostPort(v)
			ep = true
		case "[Peer]AllowedIPs":
			for f := range strings.SplitSeq(v, ",") {
				var p netip.Prefix
				if p, err = netip.ParsePrefix(strings.TrimSpace(f)); err != nil {
					break
				}
				c.AllowedIPs = append(c.AllowedIPs, p)
			}
			allowed = true
		case "[Peer]PersistentKeepalive":
			c.Keepalive, err = strconv.Atoi(v)
		default:
			// As PresharedKey or ListenPort: the app takes them, kakel
			// never sends them.
			return c, fmt.Errorf("line %d: kakel sends no %s in %s", line, k, section)
		}
		if err != nil {
			return c, fmt.Errorf("line %d: %s: %w", line, k, err)
		}
	}
	switch {
	case !priv || !addr:
		return c, errors.New("the [Interface] lacks PrivateKey or Address")
	case !pub || !ep || !allowed:
		return c, errors.New("the [Peer] lacks PublicKey, Endpoint or AllowedIPs")
	}
	return c, nil
}

// key reads a WireGuard key, 32 bytes in base64.
func key(s string) ([32]byte, error) {
	var k [32]byte
	b, err := base64.StdEncoding.DecodeString(s)
	if err == nil && len(b) != len(k) {
		err = fmt.Errorf("%d bytes, not %d", len(b), len(k))
	}
	copy(k[:], b)
	return k, err
}

// Phone is a tunnel up, as the WireGuard app has it with the tunnel on.
type Phone struct {
	Config Config
	dev    *device.Device
	net    *netstack.Net
}

// Up parses text and turns the tunnel on. It does not wait for a
// handshake: WireGuard makes one when the first packet goes out, as the
// app does. Close turns it off.
func Up(text string) (*Phone, error) {
	c, err := Parse(text)
	if err != nil {
		return nil, err
	}
	// The endpoint as the app resolves it, once, when the tunnel turns on.
	ep, err := net.ResolveUDPAddr("udp", c.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("endpoint %s: %w", c.Endpoint, err)
	}
	var dns []netip.Addr
	if c.DNS.IsValid() {
		dns = append(dns, c.DNS)
	}
	tun, tnet, err := netstack.CreateNetTUN([]netip.Addr{c.Address}, dns, c.MTU)
	if err != nil {
		return nil, err
	}
	dev, err := start(tun, c, ep)
	if err != nil {
		return nil, err
	}
	return &Phone{Config: c, dev: dev, net: tnet}, nil
}

// start runs WireGuard on tun with c, its endpoint resolved to ep, and
// turns it on.
func start(tun tun.Device, c Config, ep *net.UDPAddr) (*device.Device, error) {
	dev := device.NewDevice(tun, conn.NewStdNetBind(), device.NewLogger(device.LogLevelError, "wgphone: "))
	var uapi strings.Builder
	fmt.Fprintf(&uapi, "private_key=%s\npublic_key=%s\nendpoint=%s\n",
		hex.EncodeToString(c.PrivateKey[:]), hex.EncodeToString(c.PublicKey[:]), ep)
	if c.Keepalive > 0 {
		fmt.Fprintf(&uapi, "persistent_keepalive_interval=%d\n", c.Keepalive)
	}
	for _, p := range c.AllowedIPs {
		fmt.Fprintf(&uapi, "allowed_ip=%s\n", p)
	}
	if err := dev.IpcSet(uapi.String()); err != nil {
		dev.Close()
		return nil, err
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return nil, err
	}
	return dev, nil
}

// Close turns the tunnel off. Connections through it end.
func (p *Phone) Close() { p.dev.Close() }

// DialContext dials through the tunnel, as an app on the phone does.
func (p *Phone) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return p.net.DialContext(ctx, network, addr)
}

// Dial dials through the tunnel, giving up after within.
func (p *Phone) Dial(network, addr string, within time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	return p.net.DialContext(ctx, network, addr)
}

// HTTP is a client whose every connection goes through the tunnel, each
// request on a connection of its own, as a test wants a fresh path.
func (p *Phone) HTTP(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{DialContext: p.net.DialContext, DisableKeepAlives: true},
	}
}

// LookupHost looks name up at the config's DNS server, through the
// tunnel. With no DNS in the config, it fails.
func (p *Phone) LookupHost(ctx context.Context, name string) ([]string, error) {
	return p.net.LookupContextHost(ctx, name)
}

// Handshake is when the last handshake with the relay was, the zero time
// when none has been.
func (p *Phone) Handshake() (time.Time, error) { return handshake(p.dev) }

// handshake is when dev's last handshake was, the zero time for none.
func handshake(dev *device.Device) (time.Time, error) {
	s, err := dev.IpcGet()
	if err != nil {
		return time.Time{}, err
	}
	var sec, nsec int64
	for line := range strings.SplitSeq(s, "\n") {
		k, v, _ := strings.Cut(line, "=")
		switch k {
		case "last_handshake_time_sec":
			sec, _ = strconv.ParseInt(v, 10, 64)
		case "last_handshake_time_nsec":
			nsec, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if sec == 0 && nsec == 0 {
		return time.Time{}, nil
	}
	return time.Unix(sec, nsec), nil
}

// AwaitHandshake sends a packet into the tunnel, which starts a
// handshake if none has been, and waits up to within for the tunnel to
// have one. A relay that does not take the phone's key never completes
// it. It is for a tunnel just turned on: one that already had a
// handshake returns at once.
func (p *Phone) AwaitHandshake(within time.Duration) error {
	// Any packet into the tunnel's range starts one, and a UDP one needs
	// no answer: to port 9 (discard) of the first address of the first
	// range, the relay's own.
	if len(p.Config.AllowedIPs) > 0 {
		to := netip.AddrPortFrom(p.Config.AllowedIPs[0].Masked().Addr().Next(), 9)
		if c, err := p.net.DialUDPAddrPort(netip.AddrPort{}, to); err == nil {
			_, _ = c.Write([]byte{0})
			_ = c.Close()
		}
	}
	for end := time.Now().Add(within); ; time.Sleep(50 * time.Millisecond) {
		h, err := p.Handshake()
		if err != nil {
			return err
		}
		if !h.IsZero() {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("no handshake with %s within %v", p.Config.Endpoint, within)
		}
	}
}
