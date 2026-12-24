//go:build linux

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Stand-ins for what a machine's own system does, run on the machine
// under their names: the lab's program is linked as systemctl,
// journalctl, loginctl, sudo, curl and xdg-open in a folder first on each
// machine's PATH. They keep their state in ~/.lab, and touch nothing of
// the computer the lab runs on.

// standIns are the names the lab's program answers to on a machine.
var standIns = []string{"systemctl", "journalctl", "loginctl", "sudo", "curl", "xdg-open"}

// standIn runs the stand-in called name, and returns the exit code.
func standIn(name string, args []string) int {
	var err error
	code := 1
	switch name {
	case "systemctl":
		code, err = systemctl(args)
	case "journalctl":
		code, err = journalctl(args)
	case "loginctl":
		code, err = loginctl(args)
	case "sudo":
		code, err = sudo(args)
	case "curl":
		code, err = curl(args)
	case "xdg-open":
		code, err = xdgOpen(args)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		if code == 0 {
			code = 1
		}
	}
	return code
}

// labHome is ~/.lab, where the stand-ins keep what they know.
func labHome(parts ...string) string {
	return filepath.Join(append([]string{os.Getenv("HOME"), ".lab"}, parts...)...)
}

// unitName is a unit's name with .service.
func unitName(s string) string {
	if !strings.Contains(s, ".") {
		s += ".service"
	}
	return s
}

// unitFile is where the user's unit called name is.
func unitFile(name string) string {
	return filepath.Join(os.Getenv("HOME"), ".config", "systemd", "user", unitName(name))
}

// alive reports whether the process whose ID the file at path holds runs.
func alive(path string) (int, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, syscall.Kill(pid, 0) == nil
}

func systemctl(args []string) (int, error) {
	if len(args) == 0 || args[0] != "--user" {
		return 1, errors.New("the lab's machines have only systemctl --user: there is no root here")
	}
	args = args[1:]
	if len(args) == 0 {
		return 1, errors.New("what? as daemon-reload, enable --now kakel, status kakel")
	}
	op, rest := args[0], args[1:]
	now := slices.Contains(rest, "--now")
	rest = slices.DeleteFunc(slices.Clone(rest), func(s string) bool { return strings.HasPrefix(s, "-") })
	dir := labHome("systemd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 1, err
	}
	switch op {
	case "daemon-reload":
		return 0, nil
	case "enable", "disable", "start", "stop", "restart", "is-active", "is-enabled", "status", "show":
	default:
		return 1, fmt.Errorf("the lab's systemctl doesn't know %q", op)
	}
	code := 0
	for _, u := range rest {
		u = unitName(u)
		sup := filepath.Join(dir, u+".pid")
		switch op {
		case "enable":
			if _, err := os.Stat(unitFile(u)); err != nil {
				return 1, fmt.Errorf("unit %s does not exist", u)
			}
			if err := os.WriteFile(filepath.Join(dir, u+".enabled"), nil, 0o600); err != nil {
				return 1, err
			}
			fmt.Fprintf(os.Stderr, "Created symlink for %s (in the lab: it starts as the machine does).\n", u)
			if now {
				if err := startUnit(u); err != nil {
					return 1, err
				}
			}
		case "disable":
			_ = os.Remove(filepath.Join(dir, u+".enabled"))
			if now {
				stopUnit(u)
			}
		case "start":
			if _, ok := alive(sup); ok {
				continue
			}
			if err := startUnit(u); err != nil {
				return 1, err
			}
		case "restart":
			stopUnit(u)
			if err := startUnit(u); err != nil {
				return 1, err
			}
		case "stop":
			stopUnit(u)
		case "is-active":
			if _, ok := alive(sup); ok {
				fmt.Println("active")
			} else {
				fmt.Println("inactive")
				code = 3
			}
		case "is-enabled":
			if _, err := os.Stat(filepath.Join(dir, u+".enabled")); err == nil {
				fmt.Println("enabled")
			} else {
				fmt.Println("disabled")
				code = 1
			}
		case "show":
			main, _ := alive(filepath.Join(dir, u+".main"))
			if _, ok := alive(sup); !ok {
				main = 0
			}
			fmt.Println(main)
		case "status":
			state := "inactive (dead)"
			if _, ok := alive(sup); ok {
				state = "active (running)"
			} else {
				code = 3
			}
			main, _ := alive(filepath.Join(dir, u+".main"))
			fmt.Printf("● %s\n     Loaded: %s\n     Active: %s\n   Main PID: %d\n\n", u, unitFile(u), state, main)
			_, _ = journalctl([]string{"--user", "-u", u, "-n", "10", "--no-pager"})
		}
	}
	return code, nil
}

// startUnit starts the unit's keeper, which runs its ExecStart, in a
// session of its own, so it goes on when what started it ends.
func startUnit(u string) error {
	if _, err := os.Stat(unitFile(u)); err != nil {
		return fmt.Errorf("unit %s does not exist", u)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, "__unit", u)
	cmd.Dir = os.Getenv("HOME")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := os.WriteFile(labHome("systemd", u+".pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// stopUnit stops the unit's keeper, which stops its program first.
func stopUnit(u string) {
	sup := labHome("systemd", u+".pid")
	pid, ok := alive(sup)
	if !ok {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for range 150 {
		if _, ok := alive(sup); !ok {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// keepUnit runs the unit u as systemd would: its ExecStart, again after
// RestartSec when it fails and Restart says so, with what it writes kept
// for journalctl.
func keepUnit(u string) int {
	b, err := os.ReadFile(unitFile(u))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var start []string
	restart, wait := "no", 100*time.Millisecond
	for l := range strings.Lines(string(b)) {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		switch k {
		case "ExecStart":
			start = unitWords(v)
		case "Restart":
			restart = v
		case "RestartSec":
			if s, err := strconv.Atoi(v); err == nil {
				wait = time.Duration(s) * time.Second
			}
		}
	}
	journal, err := os.OpenFile(labHome("systemd", u+".journal"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = journal.Close() }()
	say := func(pid int, line string) {
		_, _ = fmt.Fprintf(journal, "%d\t%d\t%s\n", time.Now().UnixNano(), pid, line)
	}
	defer func() { _ = os.Remove(labHome("systemd", u+".pid")) }()
	if len(start) == 0 {
		say(os.Getpid(), u+" has no ExecStart.")
		return 1
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	for {
		cmd := exec.Command(start[0], start[1:]...)
		cmd.Dir = os.Getenv("HOME")
		out, err := cmd.StdoutPipe()
		if err == nil {
			cmd.Stderr = cmd.Stdout
			err = cmd.Start()
		}
		if err != nil {
			say(os.Getpid(), fmt.Sprintf("Failed to start %s: %v", u, err))
			return 1
		}
		_ = os.WriteFile(labHome("systemd", u+".main"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
		say(os.Getpid(), "Started "+u+".")
		read := make(chan struct{})
		go func() {
			defer close(read)
			s := bufio.NewScanner(out)
			s.Buffer(make([]byte, 64<<10), 1<<20)
			for s.Scan() {
				say(cmd.Process.Pid, s.Text())
			}
		}()
		ended := make(chan error, 1)
		go func() { <-read; ended <- cmd.Wait() }()
		select {
		case <-stop:
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-ended:
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				<-ended
			}
			say(os.Getpid(), "Stopped "+u+".")
			return 0
		case err := <-ended:
			if err == nil {
				say(os.Getpid(), u+": Deactivated successfully.")
			} else {
				say(os.Getpid(), fmt.Sprintf("%s: Main process exited, %v", u, err))
			}
			if restart == "no" || restart == "on-failure" && err == nil {
				return 0
			}
			select {
			case <-stop:
				return 0
			case <-time.After(wait):
			}
		}
	}
}

// unitWords splits an ExecStart value into its words, as systemd does for
// what sysunit.Quote writes: words in double quotes, with \\, \", %% and
// $$ inside.
func unitWords(s string) []string {
	var words []string
	var w strings.Builder
	in, had := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case in && c == '\\' && i+1 < len(s):
			i++
			w.WriteByte(s[i])
		case in && (c == '%' || c == '$') && i+1 < len(s) && s[i+1] == c:
			i++
			w.WriteByte(c)
		case c == '"':
			in, had = !in, true
		case !in && (c == ' ' || c == '\t'):
			if had || w.Len() > 0 {
				words = append(words, w.String())
			}
			w.Reset()
			had = false
		default:
			w.WriteByte(c)
		}
	}
	if had || w.Len() > 0 {
		words = append(words, w.String())
	}
	return words
}

func journalctl(args []string) (int, error) {
	var unit string
	var since time.Time
	cat, follow, last := false, false, 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch {
		case a == "-u" || a == "--unit":
			unit = next()
		case strings.HasPrefix(a, "--unit="):
			unit = strings.TrimPrefix(a, "--unit=")
		case a == "--since":
			v := next()
			if f, err := strconv.ParseFloat(strings.TrimPrefix(v, "@"), 64); err == nil {
				since = time.Unix(0, int64(f*1e9))
			}
		case a == "-o" || a == "--output":
			cat = next() == "cat"
		case a == "-f" || a == "--follow":
			follow = true
		case a == "-e" || a == "--pager-end":
			last = 1000
		case a == "-n" || a == "--lines":
			last, _ = strconv.Atoi(next())
		}
	}
	if unit == "" {
		return 1, errors.New("the lab's journalctl shows one unit: give -u kakel")
	}
	host, _ := os.Hostname()
	path := labHome("systemd", unitName(unit)+".journal")
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Println("-- No entries --")
		return 0, nil
	}
	if err != nil {
		return 1, err
	}
	defer func() { _ = f.Close() }()
	show := func(l string) string {
		parts := strings.SplitN(strings.TrimRight(l, "\n"), "\t", 3)
		if len(parts) < 3 {
			return ""
		}
		ns, _ := strconv.ParseInt(parts[0], 10, 64)
		at := time.Unix(0, ns)
		if at.Before(since) {
			return ""
		}
		if cat {
			return parts[2] + "\n"
		}
		return fmt.Sprintf("%s %s kakel[%s]: %s\n", at.Format("Jan 02 15:04:05"), host, parts[1], parts[2])
	}
	r := bufio.NewReader(f)
	var lines []string
	for {
		l, err := r.ReadString('\n')
		if s := show(l); s != "" && err == nil {
			lines = append(lines, s)
		}
		if err != nil {
			break
		}
	}
	if last > 0 && len(lines) > last {
		lines = lines[len(lines)-last:]
	}
	for _, l := range lines {
		fmt.Print(l)
	}
	for follow {
		l, err := r.ReadString('\n')
		if err == io.EOF {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if err != nil {
			return 1, err
		}
		fmt.Print(show(l))
	}
	return 0, nil
}

func loginctl(args []string) (int, error) {
	path := labHome("linger")
	if len(args) == 0 {
		return 1, errors.New("the lab's loginctl knows show-user, enable-linger and disable-linger")
	}
	switch args[0] {
	case "show-user":
		if b, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(b)) == "yes" {
			fmt.Println("yes")
		} else {
			fmt.Println("no")
		}
		return 0, nil
	case "enable-linger", "disable-linger":
		if os.Getenv("LAB_SUDO") != "1" {
			return 1, errors.New("Could not enable linger: Access denied (in the lab too: run it with sudo)")
		}
		v := "yes"
		if args[0] == "disable-linger" {
			v = "no"
		}
		if err := os.MkdirAll(labHome(), 0o700); err != nil {
			return 1, err
		}
		return 0, os.WriteFile(path, []byte(v+"\n"), 0o600)
	}
	return 1, fmt.Errorf("the lab's loginctl doesn't know %q", args[0])
}

// sudo runs a command as Robin, who may: there is no root in the lab.
// Robin is asked for no password.
func sudo(args []string) (int, error) {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		args = args[1:]
	}
	if len(args) == 0 {
		return 1, errors.New("usage: sudo command")
	}
	fmt.Fprintln(os.Stderr, "(the lab's sudo: run as Robin, as there is no root in the lab)")
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "LAB_SUDO=1")
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

// curl fetches what install.sh fetches from GitHub, from the lab's own
// copy of a release, and nothing else: the lab has no internet.
func curl(args []string) (int, error) {
	var url, out string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-o" || a == "--output":
			if i+1 < len(args) {
				i++
				out = args[i]
			}
		case strings.HasPrefix(a, "-"):
		default:
			url = a
		}
	}
	self, err := os.Executable()
	if err != nil {
		return 1, err
	}
	release := filepath.Join(filepath.Dir(self), "release")
	tag, err := os.ReadFile(filepath.Join(release, "tag"))
	if err != nil {
		return 1, err
	}
	var body []byte
	const repo = "marrasen/kakel"
	switch {
	case url == "https://raw.githubusercontent.com/"+repo+"/main/install.sh":
		body, err = os.ReadFile(filepath.Join(release, "install.sh"))
	case url == "https://api.github.com/repos/"+repo+"/releases/latest":
		body = fmt.Appendf(nil, "{\n  \"tag_name\": %q,\n  \"prerelease\": false\n}\n", strings.TrimSpace(string(tag)))
	case url == "https://api.github.com/repos/"+repo+"/releases":
		body = fmt.Appendf(nil, "[\n  {\n    \"tag_name\": %q,\n    \"prerelease\": true\n  }\n]\n", strings.TrimSpace(string(tag)))
	case strings.HasPrefix(url, "https://github.com/"+repo+"/releases/download/"+strings.TrimSpace(string(tag))+"/"):
		body, err = os.ReadFile(filepath.Join(release, filepath.Base(url)))
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "curl: (22) The requested URL returned error: 404\n")
			return 22, nil
		}
	default:
		fmt.Fprintf(os.Stderr, "curl: (6) Could not resolve host (the lab has no internet; its curl fetches only what install.sh fetches)\n")
		return 6, nil
	}
	if err != nil {
		return 1, err
	}
	if out != "" {
		return 0, os.WriteFile(out, body, 0o644)
	}
	_, err = os.Stdout.Write(body)
	return 0, err
}

// xdgOpen notes what kakel asked to open: the lab has no web browser.
func xdgOpen(args []string) (int, error) {
	if err := os.MkdirAll(labHome(), 0o700); err != nil {
		return 1, err
	}
	f, err := os.OpenFile(labHome("opened"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 1, err
	}
	defer func() { _ = f.Close() }()
	_, err = fmt.Fprintf(f, "%s %s\n", time.Now().Format("15:04:05"), strings.Join(args, " "))
	return 0, err
}

// boot is what a machine does as it starts: the user services of a user
// who lingers, and on a machine with a screen, Robin signs in, which
// starts what is in ~/.config/autostart.
func boot() int {
	if b, err := os.ReadFile(labHome("linger")); err == nil && strings.TrimSpace(string(b)) == "yes" {
		on, _ := filepath.Glob(labHome("systemd", "*.enabled"))
		for _, e := range on {
			u := strings.TrimSuffix(filepath.Base(e), ".enabled")
			if err := startUnit(u); err != nil {
				fmt.Fprintf(os.Stderr, "start %s: %v\n", u, err)
			}
		}
	}
	if os.Getenv("DISPLAY") == "" {
		return 0
	}
	files, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".config", "autostart", "*.desktop"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for l := range strings.Lines(string(b)) {
			v, ok := strings.CutPrefix(strings.TrimSpace(l), "Exec=")
			if !ok {
				continue
			}
			var words []string
			for _, w := range unitWords(v) {
				if len(w) == 2 && w[0] == '%' {
					continue
				}
				words = append(words, w)
			}
			if len(words) == 0 {
				break
			}
			log, err := os.OpenFile(labHome("autostart.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				break
			}
			cmd := exec.Command(words[0], words[1:]...)
			cmd.Dir, cmd.Stdout, cmd.Stderr = os.Getenv("HOME"), log, log
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if err := cmd.Start(); err != nil {
				fmt.Fprintf(os.Stderr, "start %s: %v\n", f, err)
			} else {
				fmt.Printf("signed in: started %s\n", strings.Join(words, " "))
				_ = cmd.Process.Release()
			}
			_ = log.Close()
			break
		}
	}
	return 0
}
