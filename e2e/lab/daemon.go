//go:build linux

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The lab's daemon holds the pretend internet: the routers, the machines'
// namespaces, their screens, and the processes started on them. It runs
// in a network namespace of its own, in a Docker container or in a user
// namespace, and the lab's commands talk to it over lab.sock.

// machineSpec is one of Robin's computers.
type machineSpec struct {
	name, host, place, about string
	screen                   bool
	display                  int
}

var machineSpecs = []machineSpec{
	{"desktop", "robin-desktop", "home", "Robin's desktop at home, which stays on (Windows, played by Linux)", true, 1},
	{"laptop", "robin-laptop", "home", "Robin's laptop (Windows, played by Linux)", true, 2},
	{"office", "robin-office", "office", "the Linux workstation at the office", true, 3},
	{"cabin", "cabin", "cabin", "the small Linux box in the cabin, with no screen", false, 0},
}

// placeSpecs are the places, with their routers' addresses.
var placeSpecs = []struct{ name, about, wan, lan string }{
	{"home", "Robin's home", "203.0.113.10", "192.168.1.0/24"},
	{"office", "the office", "203.0.113.20", "10.20.0.0/24"},
	{"cabin", "the cabin, behind a mobile router", "203.0.113.30", "192.168.8.0/24"},
	{"hotspot", "a phone's hotspot, on mobile data", "203.0.113.40", "172.20.10.0/28"},
}

// screenSize is each screen's size.
const screenW, screenH = 1440, 900

type machine struct {
	machineSpec
	dir, home string
	ns        *netns
	on        bool
	// link is the cable's end at the router, "" while unplugged.
	link string
	addr netip.Addr
	xvfb *exec.Cmd
	clip *clipOwner
	jobs int
}

type daemon struct {
	dir      string
	uid, gid int
	docker   bool
	mu       sync.Mutex
	places   map[string]*place
	machines map[string]*machine
	ln       net.Listener
	stopping chan struct{}
}

// runDaemon is the daemon, in its namespaces, until it is told to stop.
func runDaemon(dir string, uid, gid int, docker bool) error {
	d := &daemon{dir: dir, uid: uid, gid: gid, docker: docker, places: map[string]*place{}, machines: map[string]*machine{}, stopping: make(chan struct{})}
	if err := d.mounts(); err != nil {
		return err
	}
	if err := startInternet(); err != nil {
		return err
	}
	for i, p := range placeSpecs {
		pl, err := addPlace(p.name, p.about, p.wan, p.lan, i+1)
		if err != nil {
			return err
		}
		d.places[p.name] = pl
	}
	if err := d.writeHosts(); err != nil {
		return err
	}
	for _, s := range machineSpecs {
		m := &machine{machineSpec: s, dir: filepath.Join(dir, "machines", s.name)}
		m.home = filepath.Join(m.dir, "home")
		d.machines[s.name] = m
		if err := d.powerOn(m, false); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	sock := filepath.Join(dir, "lab.sock")
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	d.ln = ln
	if err := os.Chmod(sock, 0o666); err != nil {
		return err
	}
	_ = os.Lchown(sock, uid, gid)
	fmt.Println("the lab is up")
	for {
		c, err := ln.Accept()
		if err != nil {
			select {
			case <-d.stopping:
				return nil
			default:
				return err
			}
		}
		go d.serve(c.(*net.UnixConn))
	}
}

// mounts gives the daemon and all it starts a hosts file the router's
// DDNS writes, a user called robin, and private X sockets.
func (d *daemon) mounts() error {
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("mounts of the lab's own: %w", err)
	}
	if err := os.MkdirAll("/tmp/.X11-unix", 0o1777); err != nil {
		return err
	}
	if !d.docker {
		// The X sockets, private to the lab: Xvfb finds a display number
		// taken by a socket in /tmp/.X11-unix.
		if err := unix.Mount("tmpfs", "/tmp/.X11-unix", "tmpfs", 0, "mode=1777"); err != nil {
			return fmt.Errorf("a folder for the lab's displays: %w", err)
		}
	}
	_ = os.Chmod("/tmp/.X11-unix", 0o1777)
	// Robin, with the user's own ID, so files stay the user's.
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return err
	}
	var pw, gr strings.Builder
	for l := range strings.Lines(string(passwd)) {
		f := strings.Split(l, ":")
		if len(f) > 2 && (f[2] == strconv.Itoa(d.uid) || f[0] == "robin") {
			continue
		}
		pw.WriteString(l)
	}
	fmt.Fprintf(&pw, "robin:x:%d:%d:Robin:/home/robin:/bin/bash\n", d.uid, d.gid)
	group, err := os.ReadFile("/etc/group")
	if err != nil {
		return err
	}
	for l := range strings.Lines(string(group)) {
		f := strings.Split(l, ":")
		if len(f) > 2 && (f[2] == strconv.Itoa(d.gid) || f[0] == "robin") {
			continue
		}
		gr.WriteString(l)
	}
	fmt.Fprintf(&gr, "robin:x:%d:\n", d.gid)
	for name, body := range map[string]string{"passwd": pw.String(), "group": gr.String(), "hosts": ""} {
		path := filepath.Join(d.dir, "etc", name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			return err
		}
		if err := unix.Mount(path, "/etc/"+name, "", unix.MS_BIND, ""); err != nil {
			return fmt.Errorf("the lab's /etc/%s: %w", name, err)
		}
	}
	return nil
}

// writeHosts writes the names the routers' DDNS keep, in the same file,
// so the bind mount of it stays.
func (d *daemon) writeHosts() error {
	var b strings.Builder
	b.WriteString("127.0.0.1 localhost\n::1 localhost\n")
	for _, s := range placeSpecs {
		if p := d.places[s.name]; p.ddns != "" {
			fmt.Fprintf(&b, "%s %s\n", p.wan, p.ddns)
		}
	}
	return os.WriteFile(filepath.Join(d.dir, "etc", "hosts"), []byte(b.String()), 0o644)
}

// env is what a program on m starts with.
func (d *daemon) env(m *machine) []string {
	env := []string{
		"HOME=" + m.home, "USER=robin", "LOGNAME=robin", "SHELL=/bin/bash",
		"PATH=" + filepath.Join(d.dir, "bin") + ":/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"LANG=C.UTF-8", "TERM=xterm-256color", "XDG_RUNTIME_DIR=" + filepath.Join(m.home, ".run"),
		// A bus that isn't there, never the desktop's own.
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent/bus",
		"LAB_MACHINE=" + m.name,
	}
	if m.screen {
		env = append(env, "DISPLAY=:"+strconv.Itoa(m.display))
	}
	for _, name := range []string{"GALLIUM_DRIVER", "LIBGL_ALWAYS_SOFTWARE"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// command is a program on m, run as Robin, in Robin's home.
func (d *daemon) command(m *machine, name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = m.home, d.env(m)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if d.docker {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(d.uid), Gid: uint32(d.gid)}
	}
	return cmd
}

// start starts cmd on m, with none of the daemon's own rights.
func (d *daemon) start(m *machine, cmd *exec.Cmd) error {
	return in(m.ns, func() error {
		if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
			return err
		}
		return cmd.Start()
	})
}

// plug puts m on the LAN of its place.
func (d *daemon) plug(m *machine) error {
	p := d.places[m.place]
	m.addr = p.addressFor(m.name)
	m.link = "to-" + m.name
	if err := ip(p.router, "link add "+m.link+" type veth peer name eth0 netns "+m.ns.path(), m.ns); err != nil {
		return err
	}
	steps := []struct {
		ns *netns
		a  string
	}{
		{p.router, "link set " + m.link + " master lan up"},
		{m.ns, fmt.Sprintf("addr add %s/%d dev eth0", m.addr, p.net.Bits())},
		{m.ns, "link set eth0 up"},
		{m.ns, "route add default via " + p.gateway().String()},
	}
	for _, s := range steps {
		if err := ip(s.ns, s.a); err != nil {
			return err
		}
	}
	return nil
}

// unplug takes m off its LAN.
func (d *daemon) unplug(m *machine) error {
	if m.link == "" {
		return nil
	}
	err := ip(d.places[m.place].router, "link del "+m.link)
	m.link = ""
	return err
}

// powerOn starts m: its network, its screen, and with boot, what starts
// with it.
func (d *daemon) powerOn(m *machine, boot bool) error {
	if m.on {
		return nil
	}
	var err error
	if m.ns == nil {
		if m.ns, err = newNS(m.host); err != nil {
			return err
		}
	}
	if err := d.plug(m); err != nil {
		return err
	}
	if m.screen {
		_ = os.Remove(fmt.Sprintf("/tmp/.X11-unix/X%d", m.display))
		m.xvfb = d.command(m, "Xvfb", ":"+strconv.Itoa(m.display), "-screen", "0", fmt.Sprintf("%dx%dx24", screenW, screenH), "-nolisten", "tcp", "-nolock")
		log, err := os.OpenFile(filepath.Join(m.dir, "xvfb.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		m.xvfb.Stdout, m.xvfb.Stderr = log, log
		err = d.start(m, m.xvfb)
		_ = log.Close()
		_ = os.Lchown(log.Name(), d.uid, d.gid)
		if err != nil {
			return fmt.Errorf("Xvfb: %w", err)
		}
		xvfb := m.xvfb
		go func() { _ = xvfb.Wait() }()
		ready := false
		for range 100 {
			if x, err := dialX(m.display); err == nil {
				x.close()
				ready = true
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !ready {
			return fmt.Errorf("its screen, Xvfb :%d, didn't start: see %s", m.display, filepath.Join(m.dir, "xvfb.log"))
		}
		go func() {
			if err := runWM(m.display); err != nil {
				fmt.Printf("%s's window manager: %v\n", m.name, err)
			}
		}()
	}
	m.on = true
	if boot {
		cmd := d.command(m, filepath.Join(d.dir, "lab"), "__boot")
		log, err := os.OpenFile(filepath.Join(m.dir, "boot.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer func() { _ = log.Close(); _ = os.Lchown(log.Name(), d.uid, d.gid) }()
		cmd.Stdout, cmd.Stderr = log, log
		if err := d.start(m, cmd); err != nil {
			return err
		}
		return cmd.Wait()
	}
	return nil
}

// processes are the IDs of the processes running on m.
func (d *daemon) processes(m *machine) []int {
	var pids []int
	if m.ns == nil {
		return nil
	}
	links, _ := filepath.Glob("/proc/[0-9]*/ns/net")
	for _, l := range links {
		if at, err := os.Readlink(l); err != nil || at != m.ns.id {
			continue
		}
		if pid, err := strconv.Atoi(strings.Split(l, "/")[2]); err == nil && pid != os.Getpid() {
			pids = append(pids, pid)
		}
	}
	return pids
}

// powerOff ends every process on m, as a cut cable and power do.
func (d *daemon) powerOff(m *machine) error {
	if m.clip != nil {
		m.clip.stop()
		m.clip = nil
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		pids := d.processes(m)
		for _, pid := range pids {
			_ = syscall.Kill(pid, sig)
		}
		for range 50 {
			if len(d.processes(m)) == 0 {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	m.on = false
	return d.unplug(m)
}

// request is what a lab command asks of the daemon.
type request struct {
	Args []string `json:"args"`
}

// answer is what it says back.
type answer struct {
	Text string `json:"text"`
	Code int    `json:"code"`
}

// serve answers one command. It comes with the command's standard input,
// output and error, and for shot the file to write.
func (d *daemon) serve(c *net.UnixConn) {
	defer func() { _ = c.Close() }()
	buf := make([]byte, 1<<16)
	oob := make([]byte, unix.CmsgSpace(4*4))
	n, oobn, _, _, err := c.ReadMsgUnix(buf, oob)
	if err != nil {
		return
	}
	var files []*os.File
	if msgs, err := unix.ParseSocketControlMessage(oob[:oobn]); err == nil {
		for _, msg := range msgs {
			fds, err := unix.ParseUnixRights(&msg)
			if err != nil {
				continue
			}
			for _, fd := range fds {
				files = append(files, os.NewFile(uintptr(fd), "passed"))
			}
		}
	}
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	var req request
	if err := json.Unmarshal(buf[:n], &req); err != nil {
		_ = json.NewEncoder(c).Encode(answer{Text: err.Error(), Code: 2})
		return
	}
	text, code := d.do(c, req.Args, files)
	_ = json.NewEncoder(c).Encode(answer{Text: text, Code: code})
	if len(req.Args) > 0 && req.Args[0] == "stop" {
		close(d.stopping)
		_ = d.ln.Close()
	}
}

// fail is an answer that says what went wrong.
func fail(format string, a ...any) (string, int) { return fmt.Sprintf(format, a...), 1 }

func (d *daemon) machine(name string) (*machine, error) {
	m := d.machines[name]
	if m == nil {
		var names []string
		for _, s := range machineSpecs {
			names = append(names, s.name)
		}
		return nil, fmt.Errorf("no machine is called %q: the machines are %s", name, strings.Join(names, ", "))
	}
	return m, nil
}

// numbers reads args as whole numbers.
func numbers(args []string) ([]int, error) {
	out := make([]int, len(args))
	for i, a := range args {
		v, err := strconv.Atoi(a)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", a)
		}
		out[i] = v
	}
	return out, nil
}

// do does what args say.
func (d *daemon) do(c *net.UnixConn, args []string, files []*os.File) (string, int) {
	if len(args) == 0 {
		return fail("what? see lab help")
	}
	op, args := args[0], args[1:]
	switch op {
	case "machines", "status":
		return d.status(), 0
	case "stop":
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, m := range d.machines {
			_ = d.powerOff(m)
		}
		// Files the daemon made as root, in Docker, back to the user
		_ = filepath.WalkDir(d.dir, func(path string, _ fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Lchown(path, d.uid, d.gid)
			}
			return nil
		})
		return "stopped every machine", 0
	case "router":
		return d.router(args)
	}
	if op == "run" && len(args) > 1 && args[0] == "--bg" {
		// lab run --bg cabin ..., as well as lab run cabin --bg ...
		args = append([]string{args[1], "--bg"}, args[2:]...)
	}
	if len(args) == 0 {
		return fail("%s needs a machine: lab %s desktop ...", op, op)
	}
	d.mu.Lock()
	m, err := d.machine(args[0])
	d.mu.Unlock()
	if err != nil {
		return fail("%v", err)
	}
	args = args[1:]
	switch op {
	case "power":
		if len(args) != 1 || args[0] != "on" && args[0] != "off" {
			return fail("lab power %s on, or off", m.name)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if args[0] == "off" {
			if !m.on {
				return m.name + " is off already", 0
			}
			if err := d.powerOff(m); err != nil {
				return fail("%v", err)
			}
			return m.name + " is off: everything on it ended, and it is off its network", 0
		}
		if m.on {
			return m.name + " is on already", 0
		}
		if err := d.powerOn(m, true); err != nil {
			return fail("%v", err)
		}
		said, _ := os.ReadFile(filepath.Join(m.dir, "boot.log"))
		return m.name + " is on again" + signedIn(m, string(said)), 0
	case "move":
		if len(args) != 1 || d.places[args[0]] == nil {
			return fail("lab move %s <place>: home, office, cabin or hotspot", m.name)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if !m.on {
			m.place = args[0]
			return fmt.Sprintf("%s is off; it will be in %s when it is on", m.name, args[0]), 0
		}
		if err := d.unplug(m); err != nil {
			return fail("%v", err)
		}
		m.place = args[0]
		if err := ip(m.ns, "addr flush dev eth0"); err != nil && !strings.Contains(err.Error(), "eth0") {
			return fail("%v", err)
		}
		if err := d.plug(m); err != nil {
			return fail("%v", err)
		}
		return fmt.Sprintf("%s is now in %s, at %s", m.name, d.places[m.place].about, m.addr), 0
	case "run":
		return d.run(c, m, args, files)
	}
	if !m.on {
		return fail("%s is off: lab power %s on", m.name, m.name)
	}
	if !m.screen && op != "run" {
		return fail("%s has no screen: use lab run %s -- <command>", m.name, m.name)
	}
	return d.screen(m, op, args, files)
}

// signedIn says what started as Robin signed in.
func signedIn(m *machine, said string) string {
	var started []string
	for l := range strings.Lines(said) {
		if s, ok := strings.CutPrefix(strings.TrimSpace(l), "signed in: started "); ok {
			started = append(started, s)
		}
	}
	switch {
	case !m.screen:
		return ""
	case len(started) == 0:
		return ", and Robin signed in: nothing starts by itself"
	}
	return ", and Robin signed in, which started " + strings.Join(started, "; ")
}

// status lists the machines and places.
func (d *daemon) status() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var b strings.Builder
	b.WriteString("MACHINE  POWER  PLACE    ADDRESS        SCREEN    PROGRAMS  WHAT\n")
	for _, s := range machineSpecs {
		m := d.machines[s.name]
		power, addr := "off", "-"
		if m.on {
			power, addr = "on", m.addr.String()
		}
		screen := "none"
		if m.screen {
			screen = fmt.Sprintf("%dx%d", screenW, screenH)
		}
		fmt.Fprintf(&b, "%-8s %-6s %-8s %-14s %-9s %-9d %s\n", m.name, power, m.place, addr, screen, len(d.processes(m)), m.about)
	}
	b.WriteString("\nEach machine's home folder is " + filepath.Join(d.dir, "machines", "<machine>", "home") + ".\n")
	b.WriteString("Routers: lab router home (or office, cabin, hotspot).\n")
	return b.String()
}

// run runs a command on m, through bash, as Robin. In the foreground it
// has the lab command's input and output, and ends with it; with --bg it
// goes on alone, writing to a log.
func (d *daemon) run(c *net.UnixConn, m *machine, args []string, files []*os.File) (string, int) {
	bg := false
	for len(args) > 0 {
		if args[0] == "--bg" {
			bg = true
			args = args[1:]
			continue
		}
		if args[0] == "--" {
			args = args[1:]
		}
		break
	}
	d.mu.Lock()
	if !m.on {
		d.mu.Unlock()
		return fail("%s is off: lab power %s on", m.name, m.name)
	}
	var cmd *exec.Cmd
	// As a login shell on the machine would, with its ~/.profile, but none
	// of the /etc/profile of the computer the lab runs on.
	profile := filepath.Join(m.home, ".profile")
	if len(args) == 0 {
		cmd = d.command(m, "bash", "--noprofile", "--rcfile", profile, "-i")
	} else {
		cmd = d.command(m, "bash", "--noprofile", "--norc", "-c", ". ~/.profile\n"+strings.Join(args, " "))
	}
	var log string
	if bg {
		m.jobs++
		log = filepath.Join(m.dir, "jobs", fmt.Sprintf("%d.log", m.jobs))
		f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			d.mu.Unlock()
			return fail("%v", err)
		}
		defer func() { _ = f.Close() }()
		_ = os.Lchown(log, d.uid, d.gid)
		cmd.Stdout, cmd.Stderr = f, f
	} else if len(files) >= 3 {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = files[0], files[1], files[2]
	}
	err := d.start(m, cmd)
	d.mu.Unlock()
	if err != nil {
		return fail("%v", err)
	}
	if bg {
		go func() { _ = cmd.Wait() }()
		return fmt.Sprintf("started on %s as process %d; what it says goes to %s", m.name, cmd.Process.Pid, log), 0
	}
	// A Ctrl+C at the lab command comes as a byte, and is a Ctrl+C to what
	// it ran. The lab command's end without one is a terminal that closed,
	// as an SSH connection that ends: what it ran gets SIGHUP, as from a
	// terminal that hangs up, and goes on if it takes that.
	interrupts, gone := make(chan struct{}, 1), make(chan struct{})
	go func() {
		r := bufio.NewReader(c)
		for {
			if _, err := r.ReadByte(); err != nil {
				close(gone)
				return
			}
			select {
			case interrupts <- struct{}{}:
			default:
			}
		}
	}()
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
wait:
	for {
		select {
		case err = <-ended:
			break wait
		case <-interrupts:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		case <-gone:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
			select {
			case err = <-ended:
			case <-time.After(2 * time.Second):
				return "", 0
			}
			break wait
		}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", max(exit.ExitCode(), 1)
	}
	if err != nil {
		return fail("%v", err)
	}
	return "", 0
}

// screen does what a tester does at m's screen.
func (d *daemon) screen(m *machine, op string, args []string, files []*os.File) (string, int) {
	x, err := dialX(m.display)
	if err != nil {
		return fail("%s's screen: %v", m.name, err)
	}
	defer x.close()
	switch op {
	case "shot":
		if len(files) < 4 {
			return fail("lab shot %s <file.png>", m.name)
		}
		if err := x.shot(files[3]); err != nil {
			return fail("%v", err)
		}
		return "", 0
	case "windows":
		text, err := x.windows()
		if err != nil {
			return fail("%v", err)
		}
		return text, 0
	case "clip":
		if len(args) > 0 {
			if args[0] != "--set" || len(args) != 2 {
				return fail("lab clip %s, to read it, or lab clip %s --set 'text'", m.name, m.name)
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			if m.clip != nil {
				m.clip.stop()
			}
			if m.clip, err = own(m.display, args[1]); err != nil {
				return fail("%v", err)
			}
			return "", 0
		}
		text, err := x.clipboard()
		if err != nil {
			return fail("%v", err)
		}
		return text, 0
	}
	if err := x.startTest(); err != nil {
		return fail("%v", err)
	}
	switch op {
	case "click", "dclick", "rclick", "mclick":
		v, err2 := numbers(args)
		if err2 != nil || len(v) != 2 {
			return fail("lab %s %s <x> <y>", op, m.name)
		}
		button, n := byte(1), 1
		switch op {
		case "dclick":
			n = 2
		case "rclick":
			button = 3
		case "mclick":
			button = 2
		}
		err = x.click(v[0], v[1], button, n)
	case "hover":
		v, err2 := numbers(args)
		if err2 != nil || len(v) != 2 {
			return fail("lab hover %s <x> <y>", m.name)
		}
		err = x.move(v[0], v[1])
	case "drag":
		v, err2 := numbers(args)
		if err2 != nil || len(v) != 4 {
			return fail("lab drag %s <x1> <y1> <x2> <y2>", m.name)
		}
		err = x.drag(v[0], v[1], v[2], v[3])
	case "scroll":
		if len(args) < 3 {
			return fail("lab scroll %s <x> <y> up|down|left|right [notches]", m.name)
		}
		v, err2 := numbers(args[:2])
		if err2 != nil {
			return fail("%v", err2)
		}
		n := 3
		if len(args) > 3 {
			if n, err = strconv.Atoi(args[3]); err != nil {
				return fail("%q is not a number", args[3])
			}
		}
		err = x.scroll(v[0], v[1], args[2], n)
	case "type":
		if len(args) != 1 {
			return fail("lab type %s 'text', in quotes, as one word", m.name)
		}
		err = x.typeText(args[0])
	case "key":
		if len(args) == 0 {
			return fail("lab key %s ctrl+v [Return ...]", m.name)
		}
		for _, a := range args {
			ks, err2 := chord(a)
			if err2 != nil {
				return fail("%v", err2)
			}
			if err = x.press(ks...); err != nil {
				break
			}
		}
	default:
		return fail("lab doesn't know %q: see lab help", op)
	}
	if err != nil {
		return fail("%v", err)
	}
	return "", 0
}

// router is the stand-in for a router's page.
func (d *daemon) router(args []string) (string, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(args) == 0 {
		var b strings.Builder
		for _, s := range placeSpecs {
			p := d.places[s.name]
			fmt.Fprintf(&b, "%-8s %s: the router at %s on its LAN, %s on the internet\n", p.name, p.about, p.gateway(), p.wan)
		}
		return b.String(), 0
	}
	p := d.places[args[0]]
	if p == nil {
		return fail("no place is called %q: home, office, cabin or hotspot", args[0])
	}
	args = args[1:]
	if len(args) == 0 {
		return d.routerPage(p), 0
	}
	switch args[0] {
	case "forward":
		if len(args) != 4 && len(args) != 5 {
			return fail("lab router %s forward udp|tcp <port outside> <computer's address> [<port there>]", p.name)
		}
		proto := strings.ToLower(args[1])
		if proto != "udp" && proto != "tcp" {
			return fail("a forward is for udp or tcp, not %q", args[1])
		}
		port, err := strconv.Atoi(args[2])
		if err != nil || port < 1 || port > 65535 {
			return fail("%q is no port", args[2])
		}
		to, err := netip.ParseAddr(args[3])
		if err != nil || !p.net.Contains(to) {
			return fail("%q is no address on this router's network, %s", args[3], p.net)
		}
		inside := port
		if len(args) == 5 {
			if inside, err = strconv.Atoi(args[4]); err != nil || inside < 1 || inside > 65535 {
				return fail("%q is no port", args[4])
			}
		}
		if err := p.addForward(forward{proto, port, to, inside}); err != nil {
			return fail("%v", err)
		}
		return fmt.Sprintf("Saved: %s port %d from the internet goes to %s, port %d.", strings.ToUpper(proto), port, to, inside), 0
	case "unforward":
		if len(args) != 3 {
			return fail("lab router %s unforward udp|tcp <port outside>", p.name)
		}
		port, err := strconv.Atoi(args[2])
		if err != nil {
			return fail("%q is no port", args[2])
		}
		had, err := p.removeForward(strings.ToLower(args[1]), port)
		if err != nil {
			return fail("%v", err)
		}
		if !had {
			return "There was no such forward.", 0
		}
		return "Removed.", 0
	case "ddns":
		if len(args) != 2 {
			return fail("lab router %s ddns <name>, as robin.example.net, or ddns off", p.name)
		}
		if args[1] == "off" {
			p.ddns = ""
		} else {
			name := strings.ToLower(strings.TrimSuffix(args[1], "."))
			if !strings.Contains(name, ".") || strings.ContainsAny(name, " /:") {
				return fail("%q is no name: give one as robin.example.net", args[1])
			}
			for _, o := range d.places {
				if o != p && o.ddns == name {
					return fail("%s is taken", name)
				}
			}
			p.ddns = name
		}
		if err := d.writeHosts(); err != nil {
			return fail("%v", err)
		}
		if p.ddns == "" {
			return "Dynamic DNS is off.", 0
		}
		return fmt.Sprintf("Dynamic DNS is on: %s now leads to %s, and follows it when it changes.", p.ddns, p.wan), 0
	}
	return fail("the router's page has forward, unforward and ddns, not %q", args[0])
}

// routerPage is what the router's page shows.
func (d *daemon) routerPage(p *place) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Router of %s\n\n", p.about)
	fmt.Fprintf(&b, "Internet (WAN)\n  Status:      connected\n  IP address:  %s\n\n", p.wan)
	fmt.Fprintf(&b, "Home network (LAN)\n  Router:      %s\n  Network:     %s\n\n", p.gateway(), p.net)
	b.WriteString("Connected devices\n")
	any := false
	for _, s := range machineSpecs {
		m := d.machines[s.name]
		if m.on && m.place == p.name && m.link != "" {
			fmt.Fprintf(&b, "  %-15s %s\n", m.host, m.addr)
			any = true
		}
	}
	if !any {
		b.WriteString("  none\n")
	}
	b.WriteString("\nPort forwarding\n")
	if len(p.forwards) == 0 {
		b.WriteString("  none\n")
	}
	for _, f := range p.forwards {
		fmt.Fprintf(&b, "  %-4s port %-5d -> %s port %d\n", strings.ToUpper(f.proto), f.outside, f.to, f.insidePort)
	}
	b.WriteString("\nDynamic DNS\n")
	if p.ddns == "" {
		b.WriteString("  off\n")
	} else {
		fmt.Fprintf(&b, "  on: %s -> %s\n", p.ddns, p.wan)
	}
	fmt.Fprintf(&b, "\nChange: lab router %[1]s forward udp <port> <address> [<port there>]\n        lab router %[1]s unforward udp <port>\n        lab router %[1]s ddns <name> | off\n", p.name)
	return b.String()
}
