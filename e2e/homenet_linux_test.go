package e2e_test

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A pretend internet for the goal of "A network from nothing"
// (nothing_linux_test.go), made by an ordinary user: each computer has a
// Linux network namespace, so ports and addresses of its own, and hangs
// off the router of the house, the office or the cabin it is in. The
// routers do what a home's does: they hide what is behind them behind
// one address, and pass a port on only once it is forwarded. So what
// gets through is what would get through a real router, and a TCP port
// nobody forwarded can't be used by mistake.
//
//	the internet (this process): 203.0.113.1, where the phone is too
//	├── home    203.0.113.10, its LAN 192.168.1.0/24
//	├── office  203.0.113.20, its LAN 10.20.0.0/24
//	└── cabin   203.0.113.30, its LAN 192.168.8.0/24
//
// All addresses are ones set aside for documentation, or private.

// homeName is the home's name on the internet, and homeAddr the address
// its router has there.
const (
	homeName = "home.example.net"
	homeAddr = "203.0.113.10"
)

// insideEnv is set in the process that runs in the pretend internet. It
// names a folder it shares with the one that started it.
const insideEnv = "KAKEL_E2E_INSIDE"

// enterNetworks runs the test t names again in namespaces of its own,
// with env, and returns what it ended with. Needs are said in words:
// Linux lets an ordinary user make them, unless told not to.
func enterNetworks(t *testing.T, share string, env ...string) error {
	t.Helper()
	// The folder the names are looked up in, over /etc/hosts there
	hosts := "127.0.0.1 localhost\n" + homeAddr + " " + homeName + "\n"
	if err := os.WriteFile(filepath.Join(share, "hosts"), []byte(hosts), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^" + t.Name() + "$", "-test.v", "-test.count=1"}
	if end, ok := t.Deadline(); ok {
		// It ends first, so what it has to say is said.
		args = append(args, "-test.timeout="+untilJustBefore(end).String())
	}
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), append(env, insideEnv+"="+share)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		// Still this user in there, so kakel runs as it does on a desk,
		// and not as root: what the test needs is given it by name.
		AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SYS_ADMIN},
		// Ended with this one, as on Ctrl+C.
		Pdeathsig: syscall.SIGKILL,
	}
	// Pdeathsig counts from the thread that started it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := cmd.Start(); err != nil {
		t.Fatalf("a network namespace of the test's own: %v\n"+
			"An ordinary user may make one on most Linuxes. On Ubuntu 24.04 and later it takes\n"+
			"	sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0", err)
	}
	ours, nsErr := os.Readlink(fmt.Sprintf("/proc/%d/ns/user", cmd.Process.Pid))
	err := cmd.Wait()
	if nsErr != nil {
		t.Errorf("the test's own user namespace: %v", nsErr)
		return err
	}
	endAll(t, ours)
	return err
}

// endAll ends what still runs in the user namespace called ours: the
// kakels, their shells and the displays of a test that ran out of time.
// Nothing but this test's is in there.
func endAll(t *testing.T, ours string) {
	t.Helper()
	procs, err := filepath.Glob("/proc/[0-9]*/ns/user")
	if err != nil {
		t.Error(err)
	}
	for _, p := range procs {
		if at, err := os.Readlink(p); err != nil || at != ours {
			continue
		}
		pid, err := strconv.Atoi(strings.Split(p, "/")[2])
		if err != nil {
			continue
		}
		t.Logf("still running after the test, and ended: process %d", pid)
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// homeNet is the pretend internet.
type homeNet struct {
	t *testing.T
	// lans are the networks behind a router, by name.
	lans map[string]*lan
	// at are the computers, by their home folder.
	at map[string]*netns
	n  int
}

// netns is a computer's, or a router's, network namespace.
type netns struct {
	f *os.File
	// lan is where the computer is now, link its cable's end at the
	// router, and addr its address there.
	lan  *lan
	link string
	addr netip.Addr
}

// lan is a network behind a router of its own.
type lan struct {
	name   string
	router *netns
	// wan is the router's address on the internet, net the LAN's prefix.
	wan  netip.Addr
	net  netip.Prefix
	next netip.Addr
	// forwards are the port forwards set in the router.
	forwards []forward
}

// forward passes a port from the internet on to a computer.
type forward struct {
	proto string
	port  int
	to    netip.Addr
}

// newHomeNet builds it. It must run in the process enterNetworks starts.
func newHomeNet(t *testing.T, share string) *homeNet {
	t.Helper()
	n := &homeNet{t: t, lans: map[string]*lan{}, at: map[string]*netns{}}
	// Kept from the rest of the computer, then the names
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatalf("mounts of the test's own: %v", err)
	}
	if err := unix.Mount(filepath.Join(share, "hosts"), "/etc/hosts", "", unix.MS_BIND, ""); err != nil {
		t.Fatalf("the pretend internet's names: %v", err)
	}
	// Displays of the test's own. Xvfb finds a number taken by a socket
	// name that belongs to a network, so in here it would take a number,
	// and the file, of a display somebody else's test is using.
	if err := os.MkdirAll("/tmp/.X11-unix", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("tmpfs", "/tmp/.X11-unix", "tmpfs", 0, "mode=1777"); err != nil {
		t.Fatalf("a folder for the test's own displays: %v", err)
	}
	here := &netns{}
	n.ip(here, "link set lo up")
	n.ip(here, "link add net0 type bridge")
	n.ip(here, "addr add 203.0.113.1/24 dev net0")
	n.ip(here, "link set net0 up")
	n.addLAN("home", homeAddr, "192.168.1.0/24")
	n.addLAN("office", "203.0.113.20", "10.20.0.0/24")
	n.addLAN("cabin", "203.0.113.30", "192.168.8.0/24")
	return n
}

// addLAN puts a router on the internet at wan, with a network behind it.
func (n *homeNet) addLAN(name, wan, prefix string) {
	n.t.Helper()
	l := &lan{name: name, router: n.newNS(), wan: netip.MustParseAddr(wan), net: netip.MustParsePrefix(prefix)}
	gw := l.net.Addr().Next()
	l.next = gw
	for range 19 {
		l.next = l.next.Next()
	}
	n.ip(&netns{}, "link add wan-"+name+" type veth peer name wan netns "+l.router.path())
	n.ip(&netns{}, "link set wan-"+name+" master net0 up")
	n.ip(l.router, "addr add "+wan+"/24 dev wan")
	n.ip(l.router, "link set wan up")
	// An address of its own, which stays: a bridge given none takes the
	// lowest of what is plugged in, so a computer that came in at home
	// could change the router's, and kakel takes that for another network
	// (#507). Each router's is its own, as a café's has to be.
	n.ip(l.router, fmt.Sprintf("link add lan address 02:00:00:00:00:%02x type bridge", len(n.lans)+1))
	n.ip(l.router, fmt.Sprintf("addr add %s/%d dev lan", gw, l.net.Bits()))
	n.ip(l.router, "link set lan up")
	n.must("turn on the router's forwarding", n.in(l.router, func() error {
		return os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644)
	}))
	n.lans[name] = l
	n.setRouter(l)
}

// setRouter tells the router what a home's does by itself, and its port
// forwards. The counters count on through a change.
func (n *homeNet) setRouter(l *lan) {
	n.t.Helper()
	var pre strings.Builder
	for _, f := range l.forwards {
		fmt.Fprintf(&pre, "add rule ip r pre ip daddr %s %s dport %d dnat to %s:%d\n", l.wan, f.proto, f.port, f.to, f.port)
	}
	rules := `
add table ip r
add counter ip r tcpin
add counter ip r udpin
add chain ip r pre { type nat hook prerouting priority -100 ; }
add chain ip r post { type nat hook postrouting priority 100 ; }
add chain ip r pass { type filter hook forward priority 0 ; policy drop ; }
flush chain ip r pre
flush chain ip r post
flush chain ip r pass
add rule ip r post oifname "wan" masquerade
add rule ip r post oifname "lan" ct status dnat ip saddr ` + l.net.String() + ` masquerade
add rule ip r pass ct direction original iifname "wan" ct status dnat meta l4proto tcp counter name tcpin
add rule ip r pass ct direction original iifname "wan" ct status dnat meta l4proto udp counter name udpin
add rule ip r pass ct state established,related accept
add rule ip r pass iifname "lan" accept
add rule ip r pass iifname "wan" ct status dnat accept
` + pre.String()
	n.must("the router's rules", n.in(l.router, func() error {
		cmd := n.admin("nft", "-f", "-")
		cmd.Stdin = strings.NewReader(rules)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("nft: %w\n%s", err, out)
		}
		return nil
	}))
}

// forward forwards the port proto port of the router of the LAN the
// computer at home is in to it, in place of where it led.
func (n *homeNet) forward(proto string, port int, home string) {
	n.t.Helper()
	c := n.computer(home)
	l := c.lan
	l.forwards = slices.DeleteFunc(l.forwards, func(f forward) bool { return f.proto == proto && f.port == port })
	l.forwards = append(l.forwards, forward{proto, port, c.addr})
	n.setRouter(l)
}

// cameIn counts the datagrams, or TCP segments, that came in from the
// internet over the forwards of the LAN called name.
func (n *homeNet) cameIn(name, proto string) int {
	n.t.Helper()
	var out []byte
	n.must("the router's counters", n.in(n.lans[name].router, func() (err error) {
		out, err = n.admin("nft", "list", "counter", "ip", "r", proto+"in").CombinedOutput()
		return err
	}))
	f := strings.Fields(string(out))
	if i := slices.Index(f, "packets"); i >= 0 && i+1 < len(f) {
		if v, err := strconv.Atoi(f[i+1]); err == nil {
			return v
		}
	}
	n.t.Fatalf("the router's counter says %q", out)
	return 0
}

// countAnew has cameIn of the LAN called name start from nothing.
func (n *homeNet) countAnew(name string) {
	n.t.Helper()
	n.must("the router's counters", n.in(n.lans[name].router, func() error {
		return n.admin("nft", "reset", "counters", "table", "ip", "r").Run()
	}))
}

// computer is the network of the computer at home. A new one is at home.
func (n *homeNet) computer(home string) *netns {
	n.t.Helper()
	if n.at[home] == nil {
		n.move(home, "home")
	}
	return n.at[home]
}

// move takes the computer at home to the LAN called to, as a laptop is
// carried: its cable or Wi-Fi goes, and it gets an address there.
func (n *homeNet) move(home, to string) {
	n.t.Helper()
	c, l := n.at[home], n.lans[to]
	if c == nil {
		c = n.newNS()
		n.at[home] = c
	} else if c.link != "" {
		n.unplug(home)
	}
	n.n++
	c.lan, c.link, c.addr = l, "port"+strconv.Itoa(n.n), l.next
	l.next = l.next.Next()
	n.ip(l.router, "link add "+c.link+" type veth peer name eth0 netns "+c.path())
	n.ip(l.router, "link set "+c.link+" master lan up")
	n.ip(c, fmt.Sprintf("addr add %s/%d dev eth0", c.addr, l.net.Bits()))
	n.ip(c, "link set eth0 up")
	n.ip(c, "route add default via "+l.net.Addr().Next().String())
}

// unplug takes the computer at home off its network, as with its power
// cut. move puts it on one again.
func (n *homeNet) unplug(home string) {
	n.t.Helper()
	c := n.computer(home)
	n.ip(c.lan.router, "link del "+c.link)
	c.link = ""
}

// on runs do on the computer at home (world.on). What it starts there
// has the rights of an ordinary user, and no more.
func (n *homeNet) on(home string, do func() error) error {
	return n.in(n.computer(home), func() error {
		if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
			return err
		}
		return do()
	})
}

// in runs do in ns, on a thread that is there while it runs.
func (n *homeNet) in(ns *netns, do func() error) error {
	if ns.f == nil {
		return do()
	}
	runtime.LockOSThread()
	back, err := os.Open("/proc/thread-self/ns/net")
	if err != nil {
		runtime.UnlockOSThread()
		return err
	}
	defer func() { _ = back.Close() }()
	if err := unix.Setns(int(ns.f.Fd()), unix.CLONE_NEWNET); err != nil {
		runtime.UnlockOSThread()
		return err
	}
	err = do()
	if back := unix.Setns(int(back.Fd()), unix.CLONE_NEWNET); back != nil {
		// The thread stays locked, and so ends with its goroutine: no
		// other may run in the wrong network.
		return back
	}
	runtime.UnlockOSThread()
	return err
}

// newNS makes a network namespace with nothing but a loopback.
func (n *homeNet) newNS() *netns {
	n.t.Helper()
	ns := &netns{}
	// A thread of its own, which ends with it: it was in two networks.
	made := make(chan error)
	go func() {
		runtime.LockOSThread()
		err := unix.Unshare(unix.CLONE_NEWNET)
		if err == nil {
			ns.f, err = os.Open("/proc/thread-self/ns/net")
		}
		made <- err
	}()
	n.must("a network namespace", <-made)
	n.t.Cleanup(func() { _ = ns.f.Close() })
	n.ip(ns, "link set lo up")
	return ns
}

// path names ns to ip.
func (ns *netns) path() string { return fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), ns.f.Fd()) }

// admin is a command that may change the pretend internet.
func (n *homeNet) admin(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SYS_ADMIN}}
	return cmd
}

// ip runs ip with args in ns.
func (n *homeNet) ip(ns *netns, args string) {
	n.t.Helper()
	n.must("ip "+args, n.in(ns, func() error {
		if out, err := n.admin("ip", strings.Fields(args)...).CombinedOutput(); err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	}))
}

func (n *homeNet) must(what string, err error) {
	n.t.Helper()
	if err != nil {
		n.t.Fatalf("the pretend internet: %s: %v", what, err)
	}
}

// bound lists where the computer at home has sockets bound: proto "tcp",
// those that listen, or "udp". It reads the kernel's own table, so it
// holds every program's there.
func (n *homeNet) bound(home, proto string) ([]netip.AddrPort, error) {
	return n.boundIn(n.computer(home), proto)
}

// boundIn is bound, for the computer whose network is ns.
func (n *homeNet) boundIn(ns *netns, proto string) ([]netip.AddrPort, error) {
	var out []netip.AddrPort
	err := n.in(ns, func() error {
		for _, file := range []string{proto, proto + "6"} {
			b, err := os.ReadFile("/proc/thread-self/net/" + file)
			if err != nil {
				return err
			}
			for line := range strings.Lines(string(b)) {
				f := strings.Fields(line)
				// 0A is LISTEN
				if len(f) < 4 || f[0] == "sl" || proto == "tcp" && f[3] != "0A" {
					continue
				}
				at, err := procAddr(f[1])
				if err != nil {
					return err
				}
				out = append(out, at)
			}
		}
		return nil
	})
	return out, err
}

// whoHolds names the programs in ns that listen on TCP at at, by their
// command lines, to say whose a port seen open is.
func (n *homeNet) whoHolds(ns *netns, at netip.AddrPort) string {
	var inodes []string
	_ = n.in(ns, func() error {
		for _, file := range []string{"tcp", "tcp6"} {
			b, err := os.ReadFile("/proc/thread-self/net/" + file)
			if err != nil {
				return err
			}
			for line := range strings.Lines(string(b)) {
				f := strings.Fields(line)
				if len(f) < 10 || f[0] == "sl" || f[3] != "0A" {
					continue
				}
				if got, err := procAddr(f[1]); err == nil && got == at {
					inodes = append(inodes, "socket:["+f[9]+"]")
				}
			}
		}
		return nil
	})
	var who []string
	fds, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range fds {
		link, err := os.Readlink(fd)
		if err != nil || !slices.Contains(inodes, link) {
			continue
		}
		pid := strings.Split(fd, "/")[2]
		cmd, _ := os.ReadFile("/proc/" + pid + "/cmdline")
		w := pid + " " + strings.ReplaceAll(strings.TrimSpace(string(cmd)), "\x00", " ")
		w = strings.ReplaceAll(w, string(rune(0)), " ")
		if !slices.Contains(who, w) {
			who = append(who, w)
		}
	}
	if len(who) == 0 {
		return "held by nobody found"
	}
	return "held by " + strings.Join(who, "; ")
}

// procAddr reads an address as /proc/net/tcp writes it: 0100007F:1F90.
func procAddr(s string) (netip.AddrPort, error) {
	host, port, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(host)
	if err != nil {
		return netip.AddrPort{}, err
	}
	// Each group of 4 bytes is a number in this computer's byte order
	for i := 0; i+4 <= len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	a, ok := netip.AddrFromSlice(b)
	p, err := strconv.ParseUint(port, 16, 16)
	if !ok || err != nil {
		return netip.AddrPort{}, fmt.Errorf("the address %q in /proc/net", s)
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(p)), nil
}

// echo has the computer at home answer what is sent it at port, over UDP
// and TCP on every address, until stop. The first two results count what
// it heard.
func (n *homeNet) echo(home string, port int) (tcp, udp func() int64, stop func()) {
	n.t.Helper()
	var l net.Listener
	var c net.PacketConn
	n.must("a server on "+filepath.Base(home), n.on(home, func() (err error) {
		if l, err = net.Listen("tcp", ":"+strconv.Itoa(port)); err != nil {
			return err
		}
		c, err = net.ListenPacket("udp4", ":"+strconv.Itoa(port))
		return err
	}))
	var t, u atomic.Int64
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			t.Add(1)
			_, _ = conn.Write([]byte("here"))
			_ = conn.Close()
		}
	}()
	go func() {
		b := make([]byte, 64)
		for {
			_, from, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			u.Add(1)
			_, _ = c.WriteTo([]byte("here"), from)
		}
	}()
	stop = sync.OnceFunc(func() { _ = l.Close(); _ = c.Close() })
	n.t.Cleanup(stop)
	return t.Load, u.Load, stop
}

// reaches says whether the computer at home gets an answer from an echo
// at host and port, within two seconds.
func (n *homeNet) reaches(home, proto, host string, port int) bool {
	n.t.Helper()
	ok := false
	_ = n.on(home, func() error {
		c, err := net.DialTimeout(proto+"4", net.JoinHostPort(host, strconv.Itoa(port)), 2*time.Second)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		if proto == "udp" {
			if _, err := c.Write([]byte("hello")); err != nil {
				return err
			}
		}
		b := make([]byte, 8)
		m, _ := c.Read(b)
		ok = string(b[:m]) == "here"
		return nil
	})
	return ok
}

// unforward takes the forward of port out of the router of the LAN
// called name.
func (n *homeNet) unforward(proto string, port int, name string) {
	n.t.Helper()
	l := n.lans[name]
	l.forwards = slices.DeleteFunc(l.forwards, func(f forward) bool { return f.proto == proto && f.port == port })
	n.setRouter(l)
}

// portIs picks an address at port.
func portIs(port int) func(netip.AddrPort) bool {
	return func(a netip.AddrPort) bool { return int(a.Port()) == port }
}

// untilJustBefore is the time until a little before end.
func untilJustBefore(end time.Time) time.Duration {
	return max(time.Until(end)-20*time.Second, time.Second).Round(time.Second)
}
