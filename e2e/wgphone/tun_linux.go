package wgphone

import (
	"fmt"
	"net"
	"time"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

// Tunnel is a tunnel on a real network device, as the WireGuard app has
// one on a phone: every program there, a browser too, goes through it to
// the addresses it carries, with nothing told to. It is made in the
// network namespace of the thread that calls UpTUN, and its UDP socket is
// there too: the phone's own network.
type Tunnel struct {
	Config Config
	// Name is the network device's.
	Name string
	dev  *device.Device
}

// UpTUN parses text and turns the tunnel on, on a TUN device called name
// in the caller's network namespace. The device has no address and no
// routes yet: the caller gives it Config.Address and Config.AllowedIPs, as
// the app does. The thread must stay in that namespace until it returns.
//
// When the device changes later, wireguard-go asks its MTU from a thread
// outside that namespace, and logs "Failed to load updated MTU": the
// tunnel keeps the MTU it was made with, Config.MTU, and works on.
func UpTUN(text, name string) (*Tunnel, error) {
	c, err := Parse(text)
	if err != nil {
		return nil, err
	}
	ep, err := net.ResolveUDPAddr("udp", c.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("endpoint %s: %w", c.Endpoint, err)
	}
	t, err := tun.CreateTUN(name, c.MTU)
	if err != nil {
		return nil, fmt.Errorf("a TUN device: %w", err)
	}
	if name, err = t.Name(); err != nil {
		_ = t.Close()
		return nil, err
	}
	dev, err := start(t, c, ep)
	if err != nil {
		return nil, err
	}
	return &Tunnel{Config: c, Name: name, dev: dev}, nil
}

// Freeze stops the tunnel, as a phone asleep sends and takes nothing:
// what is sent into it is lost, and connections through it stand still.
func (t *Tunnel) Freeze() error { return t.dev.Down() }

// Thaw turns it on again, as the phone wakes. Its UDP socket is made
// anew, so the caller's thread must be in the phone's network namespace.
func (t *Tunnel) Thaw() error { return t.dev.Up() }

// Close turns the tunnel off for good, and its device goes.
func (t *Tunnel) Close() { t.dev.Close() }

// Handshake is when the last handshake with the hub was, the zero time
// when none has been.
func (t *Tunnel) Handshake() (time.Time, error) { return handshake(t.dev) }
