//go:build linux

package main

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// The pretend internet, as e2e/homenet_linux_test.go makes it for the goal
// test: each place has a router with an address on the internet, a LAN
// behind it, and port forwards that only the tester adds. Each machine has
// a network namespace of its own, plugged into the LAN of the place it is
// in. This process is the internet: 203.0.113.1, on the bridge net0.
//
// All addresses are ones set aside for documentation, or private.

// place is a network behind a router of its own.
type place struct {
	name   string
	about  string
	router *netns
	wan    netip.Addr
	net    netip.Prefix
	// next is the address the next new machine there gets, and given the
	// addresses machines had there, so one that comes back gets its own.
	next  netip.Addr
	given map[string]netip.Addr
	// forwards are the port forwards the tester added.
	forwards []forward
	// ddns is the name the router keeps pointing at its address, "" for none.
	ddns string
	// mac tells the router's LAN bridge apart from the others'.
	mac int
}

// forward passes a port from the internet on to a computer.
type forward struct {
	proto      string
	outside    int
	to         netip.Addr
	insidePort int
}

// netns is a network namespace, and the machine's UTS namespace, for its
// own host name.
type netns struct {
	net, uts *os.File
	// id is what /proc/<pid>/ns/net links to for a process in it.
	id string
}

// newNS makes a network namespace with nothing but a loopback, and for a
// machine (host not "") a UTS namespace called host.
func newNS(host string) (*netns, error) {
	ns := &netns{}
	made := make(chan error)
	// A thread of its own, which ends with it: it was in two networks.
	go func() {
		runtime.LockOSThread()
		flags := unix.CLONE_NEWNET
		if host != "" {
			flags |= unix.CLONE_NEWUTS
		}
		err := unix.Unshare(flags)
		if err == nil && host != "" {
			err = unix.Sethostname([]byte(host))
		}
		if err == nil {
			ns.net, err = os.Open("/proc/thread-self/ns/net")
		}
		if err == nil && host != "" {
			ns.uts, err = os.Open("/proc/thread-self/ns/uts")
		}
		if err == nil {
			ns.id, err = os.Readlink("/proc/thread-self/ns/net")
		}
		made <- err
	}()
	if err := <-made; err != nil {
		return nil, fmt.Errorf("a network namespace: %w", err)
	}
	if err := ip(ns, "link set lo up"); err != nil {
		return nil, err
	}
	return ns, nil
}

// path names ns to ip, which is handed it as its file 3.
func (ns *netns) path() string { return "/proc/self/fd/3" }

// in runs do on a thread in ns. The thread is thrown away after.
func in(ns *netns, do func() error) error {
	if ns == nil {
		return do()
	}
	done := make(chan error)
	go func() {
		// Never unlocked: the thread ends with the goroutine, so no other
		// goroutine runs in the wrong namespace.
		runtime.LockOSThread()
		if err := unix.Setns(int(ns.net.Fd()), unix.CLONE_NEWNET); err != nil {
			done <- err
			return
		}
		if ns.uts != nil {
			if err := unix.Setns(int(ns.uts.Fd()), unix.CLONE_NEWUTS); err != nil {
				done <- err
				return
			}
		}
		done <- do()
	}()
	return <-done
}

// admin is a command that may change the pretend internet.
func admin(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	// Root, as in Docker, has the rights already; an ordinary user in a
	// user namespace hands them on.
	if os.Geteuid() != 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SYS_ADMIN}}
	}
	return cmd
}

// ip runs ip with args in ns, nil for the internet. A namespace named by
// peer.path() in args is handed to ip as its file 3.
func ip(ns *netns, args string, peer ...*netns) error {
	return in(ns, func() error {
		cmd := admin("ip", strings.Fields(args)...)
		for _, p := range peer {
			cmd.ExtraFiles = append(cmd.ExtraFiles, p.net)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("ip %s: %w: %s", args, err, out)
		}
		return nil
	})
}

// startInternet makes the bridge every router hangs off.
func startInternet() error {
	for _, a := range []string{"link set lo up", "link add net0 type bridge", "addr add 203.0.113.1/24 dev net0", "link set net0 up"} {
		if err := ip(nil, a); err != nil {
			return err
		}
	}
	return nil
}

// addPlace puts a router on the internet at wan, with a LAN behind it.
func addPlace(name, about, wan, prefix string, mac int) (*place, error) {
	p := &place{name: name, about: about, wan: netip.MustParseAddr(wan), net: netip.MustParsePrefix(prefix), given: map[string]netip.Addr{}, mac: mac}
	gw := p.gateway()
	// Machines start at .20, as a home router's DHCP often does; a small
	// LAN, as a phone's hotspot, starts at .2.
	p.next = gw
	skip := 19
	if p.net.Bits() > 24 {
		skip = 1
	}
	for range skip {
		p.next = p.next.Next()
	}
	var err error
	if p.router, err = newNS(""); err != nil {
		return nil, err
	}
	if err := ip(nil, "link add wan-"+name+" type veth peer name wan netns "+p.router.path(), p.router); err != nil {
		return nil, err
	}
	steps := []struct {
		ns *netns
		a  string
	}{
		{nil, "link set wan-" + name + " master net0 up"},
		{p.router, "addr add " + wan + "/24 dev wan"},
		{p.router, "link set wan up"},
		// An address of its own, which stays: a bridge given none takes
		// the lowest of what is plugged in, and kakel takes a changed one
		// for another network (#507).
		{p.router, fmt.Sprintf("link add lan address 02:00:00:00:00:%02x type bridge", mac)},
		{p.router, fmt.Sprintf("addr add %s/%d dev lan", gw, p.net.Bits())},
		{p.router, "link set lan up"},
	}
	for _, s := range steps {
		if err := ip(s.ns, s.a); err != nil {
			return nil, err
		}
	}
	if err := in(p.router, func() error {
		return os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644)
	}); err != nil {
		return nil, fmt.Errorf("turn on the router's forwarding: %w", err)
	}
	return p, p.setRules()
}

// gateway is the router's address on its LAN.
func (p *place) gateway() netip.Addr { return p.net.Addr().Next() }

// setRules tells the router what a home's does by itself, and its port
// forwards: it hides the LAN behind its one address, lets nothing in that
// isn't forwarded, and sends a forward back in for the LAN too.
func (p *place) setRules() error {
	var pre strings.Builder
	for _, f := range p.forwards {
		fmt.Fprintf(&pre, "add rule ip r pre ip daddr %s %s dport %d dnat to %s:%d\n", p.wan, f.proto, f.outside, f.to, f.insidePort)
	}
	rules := `
add table ip r
add chain ip r pre { type nat hook prerouting priority -100 ; }
add chain ip r post { type nat hook postrouting priority 100 ; }
add chain ip r pass { type filter hook forward priority 0 ; policy drop ; }
flush chain ip r pre
flush chain ip r post
flush chain ip r pass
add rule ip r post oifname "wan" masquerade
add rule ip r post oifname "lan" ct status dnat ip saddr ` + p.net.String() + ` masquerade
add rule ip r pass ct state established,related accept
add rule ip r pass iifname "lan" accept
add rule ip r pass iifname "wan" ct status dnat accept
` + pre.String()
	return in(p.router, func() error {
		cmd := admin("nft", "-f", "-")
		cmd.Stdin = strings.NewReader(rules)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("the router's rules: nft: %w\n%s", err, out)
		}
		return nil
	})
}

// addressFor is the address the machine called name gets on the LAN: the
// one it had there before, or the next free one.
func (p *place) addressFor(name string) netip.Addr {
	if a, ok := p.given[name]; ok {
		return a
	}
	a := p.next
	p.next = p.next.Next()
	p.given[name] = a
	return a
}

// addForward adds a forward, in place of one of the same port.
func (p *place) addForward(f forward) error {
	p.forwards = slices.DeleteFunc(p.forwards, func(g forward) bool { return g.proto == f.proto && g.outside == f.outside })
	p.forwards = append(p.forwards, f)
	return p.setRules()
}

// removeForward takes the forward of port out.
func (p *place) removeForward(proto string, port int) (bool, error) {
	n := len(p.forwards)
	p.forwards = slices.DeleteFunc(p.forwards, func(g forward) bool { return g.proto == proto && g.outside == port })
	return len(p.forwards) < n, p.setRules()
}
