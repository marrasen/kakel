//go:build linux

// Command lab gives a tester fresh machines to make Robin's kakel network
// on, by hand, as USAGE.md's "Your first network" says: a home with a
// router, an office and a cabin, each machine with a home folder and a
// screen of its own. See README.md.
package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const usage = `lab: fresh machines for Robin's kakel network. See e2e/lab/README.md.

  lab start [--kakel <program>] [--docker | --userns]
                                 start the places and machines; builds kakel
                                 from this checkout unless given one
  lab stop [--keep]              stop everything the lab started, and remove
                                 its folder, unless --keep
  lab machines                   the machines, where they are, and their state

On a machine (desktop, laptop, office, cabin):
  lab run <m> [--bg] [--] <command>   run a command in bash, as Robin, in
                                 Robin's home; --bg leaves it running
  lab run <m>                    a shell there
  lab shot <m> <file.png>        a picture of the screen, 1440x900
  lab click <m> <x> <y>          also dclick (double), rclick (right),
                                 mclick (middle)
  lab hover <m> <x> <y>          move the mouse there
  lab drag <m> <x1> <y1> <x2> <y2>
  lab scroll <m> <x> <y> up|down|left|right [notches]
  lab type <m> '<text>'          type it, key by key
  lab key <m> <chord>...         as ctrl+v, Return, shift+Tab, alt+F4
  lab windows <m>                the screen's windows, bottom first, to see
                                 what covers what
  lab clip <m>                   print the clipboard
  lab clip <m> --set '<text>'    put text on the clipboard
  lab power <m> off|on           turn it off (everything on it ends) or on
                                 (Robin signs in, and what starts then starts)
  lab move <m> <place>           carry it to home, office, cabin or hotspot

The routers' pages:
  lab router                     the places and their routers
  lab router <place>             its page: internet address, devices,
                                 port forwards, dynamic DNS
  lab router <place> forward udp|tcp <port> <address> [<port there>]
  lab router <place> unforward udp|tcp <port>
  lab router <place> ddns <name> | off
`

func main() {
	name := filepath.Base(os.Args[0])
	for _, s := range standIns {
		if name == s {
			os.Exit(standIn(name, os.Args[1:]))
		}
	}
	args := os.Args[1:]
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return
	}
	var err error
	code := 0
	switch args[0] {
	case "__daemon":
		err = daemonMain(args[1:])
	case "__unit":
		code = keepUnit(args[1])
	case "__boot":
		code = boot()
	case "__probe":
		err = probe()
	case "start":
		err = start(args[1:])
	case "stop":
		err = stop(args[1:])
	default:
		code, err = call(args)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "lab: %v\n", err)
		os.Exit(1)
	}
	os.Exit(code)
}

// labDir is the lab's folder: KAKEL_LAB_DIR, or ~/.cache/kakel-lab.
func labDir() (string, error) {
	if d := os.Getenv("KAKEL_LAB_DIR"); d != "" {
		return filepath.Abs(d)
	}
	c, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(c, "kakel-lab"), nil
}

// call hands args to the daemon, with this command's standard input,
// output and error, and for shot the file to write, and says what it
// answers.
func call(args []string) (int, error) {
	dir, err := labDir()
	if err != nil {
		return 1, err
	}
	c, err := net.Dial("unix", filepath.Join(dir, "lab.sock"))
	if err != nil {
		return 1, fmt.Errorf("the lab isn't running (%v): lab start", err)
	}
	defer func() { _ = c.Close() }()
	fds := []int{0, 1, 2}
	if args[0] == "shot" {
		if len(args) != 3 {
			return 1, errors.New("lab shot <machine> <file.png>")
		}
		f, err := os.Create(args[2])
		if err != nil {
			return 1, err
		}
		defer func() { _ = f.Close() }()
		fds = append(fds, int(f.Fd()))
	}
	b, err := json.Marshal(request{Args: args})
	if err != nil {
		return 1, err
	}
	if _, _, err := c.(*net.UnixConn).WriteMsgUnix(b, unix.UnixRights(fds...), nil); err != nil {
		return 1, err
	}
	if args[0] == "run" {
		// Ctrl+C here is a Ctrl+C to what runs there; closing this
		// terminal is a terminal there that hangs up.
		interrupt := make(chan os.Signal, 1)
		signal.Notify(interrupt, os.Interrupt)
		defer signal.Stop(interrupt)
		go func() {
			for range interrupt {
				_, _ = c.Write([]byte{3})
			}
		}()
	}
	var a answer
	if err := json.NewDecoder(bufio.NewReader(c)).Decode(&a); err != nil {
		return 1, fmt.Errorf("the lab's daemon didn't answer: %w", err)
	}
	if a.Text != "" {
		out := os.Stdout
		if a.Code != 0 {
			out = os.Stderr
		}
		_, _ = fmt.Fprint(out, strings.TrimRight(a.Text, "\n")+"\n")
	}
	return a.Code, nil
}

// start makes the lab's folder, with kakel as a release has it, and
// starts the daemon.
func start(args []string) error {
	var kakel, mode, src string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--kakel":
			i++
			if i < len(args) {
				kakel = args[i]
			}
		case "--src":
			i++
			if i < len(args) {
				src = args[i]
			}
		case "--docker":
			mode = "docker"
		case "--userns":
			mode = "userns"
		default:
			return fmt.Errorf("lab start doesn't know %s", args[i])
		}
	}
	dir, err := labDir()
	if err != nil {
		return err
	}
	if c, err := net.Dial("unix", filepath.Join(dir, "lab.sock")); err == nil {
		_ = c.Close()
		return errors.New("the lab runs already: lab machines, or lab stop")
	}
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("%s is there from a lab before: lab stop removes it", dir)
	}
	if src == "" {
		if src, err = os.Getwd(); err != nil {
			return err
		}
	}
	if mode == "" {
		if mode, err = pickMode(); err != nil {
			return err
		}
	}
	if err := layOut(dir, src, kakel); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	if err := launch(dir, mode); err != nil {
		_ = stop(nil)
		return err
	}
	_, err = call([]string{"machines"})
	if err == nil {
		fmt.Println("\nThe lab is up. lab help says what it does; lab stop ends it.")
	}
	return err
}

// pickMode is userns where Linux lets an ordinary user make network
// namespaces, and Docker where it doesn't but Docker is there.
func pickMode() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(self, "__probe")
	cmd.SysProcAttr = userns()
	if out, err := cmd.CombinedOutput(); err == nil {
		return "userns", nil
	} else if _, derr := exec.Command("docker", "info").CombinedOutput(); derr == nil {
		fmt.Printf("Linux lets this user make no network namespaces of its own (%s), so the lab runs in a Docker container.\n", strings.TrimSpace(string(out)))
		return "docker", nil
	} else {
		return "", fmt.Errorf("the lab needs network namespaces. Linux gives this user none (%s), and Docker can't be used either (%v).\n"+
			"On Ubuntu 24.04 and later, an administrator can allow them with\n"+
			"	sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0", strings.TrimSpace(string(out)), derr)
	}
}

// userns is what starts a process in a user and network namespace of its
// own, with the rights to change that network.
func userns() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SYS_ADMIN},
		Setsid:      true,
	}
}

// probe tries what the daemon does first.
func probe() error {
	if out, err := admin("ip", "link", "add", "probe0", "type", "bridge").CombinedOutput(); err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return nil
}

// layOut makes the lab's folder: the lab's program and its stand-ins,
// a release of kakel as GitHub has it, and the machines' homes.
func layOut(dir, src, kakel string) error {
	for _, d := range []string{"bin", "release", "etc"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return err
		}
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := copyFile(self, filepath.Join(dir, "lab"), 0o755); err != nil {
		return err
	}
	for _, s := range standIns {
		if err := os.Symlink("../lab", filepath.Join(dir, "bin", s)); err != nil {
			return err
		}
	}
	release := filepath.Join(dir, "release")
	tag := nextBeta(src)
	exe := filepath.Join(release, "kakel")
	if kakel != "" {
		if err := copyFile(kakel, exe, 0o755); err != nil {
			return err
		}
	} else {
		fmt.Printf("Building kakel %s from %s...\n", tag, src)
		cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-X github.com/marrasen/kakel/internal/build.version="+tag, "-o", exe, ".")
		cmd.Dir, cmd.Stdout, cmd.Stderr = src, os.Stdout, os.Stderr
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("go build: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(release, "tag"), []byte(tag+"\n"), 0o644); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(src, "install.sh"), filepath.Join(release, "install.sh"), 0o644); err != nil {
		return err
	}
	name := "kakel_" + tag + "_linux_" + runtime.GOARCH + ".tar.gz"
	sum, err := tarball(exe, filepath.Join(release, name))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(release, "SHA256SUMS"), []byte(sum+" *"+name+"\n"), 0o644); err != nil {
		return err
	}
	profile := `# ~/.profile, as Debian and Ubuntu have it
if [ -n "$BASH_VERSION" ] && [ -f "$HOME/.bashrc" ]; then
	. "$HOME/.bashrc"
fi
if [ -d "$HOME/bin" ]; then
	PATH="$HOME/bin:$PATH"
fi
if [ -d "$HOME/.local/bin" ]; then
	PATH="$HOME/.local/bin:$PATH"
fi
`
	for _, m := range machineSpecs {
		home := filepath.Join(dir, "machines", m.name, "home")
		for _, d := range []string{home, filepath.Join(home, ".run"), filepath.Join(dir, "machines", m.name, "jobs")} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				return err
			}
		}
		files := map[string]string{".profile": profile, ".bashrc": "PS1='robin@\\h:\\w\\$ '\n"}
		for f, body := range files {
			if err := os.WriteFile(filepath.Join(home, f), []byte(body), 0o644); err != nil {
				return err
			}
		}
		if m.screen {
			// Downloaded from the releases page, as Robin would.
			if err := os.MkdirAll(filepath.Join(home, "Downloads"), 0o755); err != nil {
				return err
			}
			if err := copyFile(filepath.Join(release, name), filepath.Join(home, "Downloads", name), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// nextBeta is the version the next release of the checkout at src will
// have, as v0.12.2-beta.33 after v0.12.2-beta.32: a kakel built from a
// working tree runs as it is, and opens no installer, so the lab's
// release calls itself what Robin will download.
func nextBeta(src string) string {
	out, err := exec.Command("git", "-C", src, "describe", "--tags", "--abbrev=0", "--match", "v*-beta.*").Output()
	if err != nil {
		return "v0.0.1-beta.1"
	}
	tag := strings.TrimSpace(string(out))
	i := strings.LastIndexByte(tag, '.')
	n, err := strconv.Atoi(tag[i+1:])
	if err != nil {
		return "v0.0.1-beta.1"
	}
	return tag[:i+1] + strconv.Itoa(n+1)
}

func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// tarball packs exe as kakel, as a release's tarball does, and returns
// its SHA-256.
func tarball(exe, to string) (string, error) {
	b, err := os.ReadFile(exe)
	if err != nil {
		return "", err
	}
	f, err := os.Create(to)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	gz := gzip.NewWriter(io.MultiWriter(f, h))
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "kakel", Mode: 0o755, Size: int64(len(b)), ModTime: time.Now()}); err != nil {
		return "", err
	}
	if _, err := tw.Write(b); err != nil {
		return "", err
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// launch starts the daemon, and waits until it answers.
func launch(dir, mode string) error {
	uid, gid := strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	var alive func() bool
	switch mode {
	case "userns":
		cmd := exec.Command(filepath.Join(dir, "lab"), "__daemon", dir, uid, gid, "userns")
		cmd.SysProcAttr = userns()
		if err := cmd.Start(); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "daemon.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
			return err
		}
		ns, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/user", cmd.Process.Pid))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "daemon.userns"), []byte(ns), 0o600); err != nil {
			return err
		}
		ended := make(chan struct{})
		go func() { _ = cmd.Wait(); close(ended) }()
		alive = func() bool {
			select {
			case <-ended:
				return false
			default:
				return true
			}
		}
	case "docker":
		args := []string{"run", "-d", "--name", fmt.Sprintf("kakel-lab-%s-%08x", uid, crc32.ChecksumIEEE([]byte(dir))), "--network", "none",
			"--cap-add", "NET_ADMIN", "--cap-add", "SYS_ADMIN", "--cap-add", "SYS_PTRACE", "--security-opt", "apparmor=unconfined", "--security-opt", "systempaths=unconfined",
			"--memory", "6g", "--memory-swap", "6g", "--tmpfs", "/tmp:exec,mode=1777",
			"-v", "/usr:/usr:ro", "-v", "/etc:/etc:ro", "-v", dir + ":" + dir}
		// The machine's own programs and libraries, read only; nothing else
		// of the computer, so no home folder.
		for _, d := range []string{"/bin", "/sbin", "/lib", "/lib64", "/lib32"} {
			if _, err := os.Stat(d); err == nil {
				args = append(args, "-v", d+":"+d+":ro")
			}
		}
		args = append(args, "alpine:3", filepath.Join(dir, "lab"), "__daemon", dir, uid, gid, "docker")
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("docker run: %w: %s", err, out)
		}
		id := strings.TrimSpace(string(out))
		if i := strings.LastIndexByte(id, '\n'); i >= 0 {
			id = id[i+1:]
		}
		if err := os.WriteFile(filepath.Join(dir, "container"), []byte(id), 0o600); err != nil {
			return err
		}
		alive = func() bool {
			out, err := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", id).Output()
			return err == nil && strings.TrimSpace(string(out)) == "true"
		}
	default:
		return fmt.Errorf("no mode %q", mode)
	}
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if c, err := net.Dial("unix", filepath.Join(dir, "lab.sock")); err == nil {
			_ = c.Close()
			return nil
		}
		if !alive() {
			break
		}
	}
	log, _ := os.ReadFile(filepath.Join(dir, "daemon.log"))
	return fmt.Errorf("the lab's daemon didn't start:\n%s", log)
}

// daemonMain is the daemon's start: its output to daemon.log.
func daemonMain(args []string) error {
	if len(args) != 4 {
		return errors.New("__daemon dir uid gid mode")
	}
	dir := args[0]
	uid, err := strconv.Atoi(args[1])
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(args[2])
	if err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "daemon.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_ = os.Lchown(log.Name(), uid, gid)
	_ = unix.Dup2(int(log.Fd()), 1)
	_ = unix.Dup2(int(log.Fd()), 2)
	devnull, err := os.Open(os.DevNull)
	if err == nil {
		_ = unix.Dup2(int(devnull.Fd()), 0)
	}
	if err := runDaemon(dir, uid, gid, args[3] == "docker"); err != nil {
		fmt.Fprintf(os.Stderr, "the lab's daemon: %v\n", err)
		return err
	}
	return nil
}

// stop ends all the lab started, by what it wrote down as it started
// it: the daemon's process, or its container, and in a user namespace
// whatever still runs in it. Then it removes the lab's folder.
func stop(args []string) error {
	keep := len(args) > 0 && args[0] == "--keep"
	dir, err := labDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		fmt.Println("No lab runs.")
		return nil
	}
	if c, err := net.Dial("unix", filepath.Join(dir, "lab.sock")); err == nil {
		_ = c.Close()
		_, _ = call([]string{"stop"})
	}
	var errs []error
	if b, err := os.ReadFile(filepath.Join(dir, "container")); err == nil {
		id := strings.TrimSpace(string(b))
		if out, err := exec.Command("docker", "rm", "-f", id).CombinedOutput(); err != nil && !strings.Contains(string(out), "No such container") {
			errs = append(errs, fmt.Errorf("docker rm -f %s: %v: %s", id, err, out))
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "daemon.pid")); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			for range 50 {
				if syscall.Kill(pid, 0) != nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		// What still runs in the daemon's user namespace is the lab's, and
		// nothing else is in there.
		if ns, err := os.ReadFile(filepath.Join(dir, "daemon.userns")); err == nil && len(ns) > 0 {
			procs, _ := filepath.Glob("/proc/[0-9]*/ns/user")
			for _, p := range procs {
				if at, err := os.Readlink(p); err == nil && at == string(ns) {
					if pid, err := strconv.Atoi(strings.Split(p, "/")[2]); err == nil {
						_ = syscall.Kill(pid, syscall.SIGKILL)
					}
				}
			}
		}
	}
	if keep {
		_ = os.Remove(filepath.Join(dir, "lab.sock"))
		fmt.Printf("Stopped. Its folder is kept: %s. Remove it before the next lab start.\n", dir)
	} else if err := os.RemoveAll(dir); err != nil {
		errs = append(errs, err)
	} else {
		fmt.Println("Stopped, and removed " + dir + ".")
	}
	return errors.Join(errs...)
}
