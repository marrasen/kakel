// Command splittest runs packages' tests in several processes at once,
// each with its share of one package's.
//
//	go run ./internal/splittest ./app
//
// It is for packages whose tests wait more than they work, and can't run
// in parallel in one process as they set what the process shares: its
// environment, its clipboard. As with go test, only the output of a
// process that failed is shown. No result is remembered: every test runs
// each time.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "splittest:", err)
		os.Exit(1)
	}
}

// pkg is a package to test: its folder, which its tests run in, and the
// program that runs them.
type pkg struct{ path, dir, bin string }

// part is a share of pkg's tests, the i-th of n.
type part struct {
	pkg
	i, n  int
	names []string
}

func run() error {
	n := flag.Int("n", 8, "how many processes to run each package's tests in")
	timeout := flag.Duration("timeout", 10*time.Minute, "how long each process may take")
	only := flag.String("run", "", "run only the tests whose names match this")
	skip := flag.String("skip", "", "leave out the tests whose names match this")
	slow := flag.String("slow", "", "deal out the tests whose names match this first, so no two share a process or machine that needn't")
	machine := flag.String("machine", "1/1", "which share of the tests to run here, of how many: 2/3 is the second of three")
	flag.Parse()
	var share, shares int
	if _, err := fmt.Sscanf(*machine, "%d/%d", &share, &shares); err != nil || share < 1 || share > shares {
		return fmt.Errorf("-machine %s is not a share, as 2/3", *machine)
	}
	if flag.NArg() == 0 || *n < 1 {
		return errors.New("usage: splittest [-n processes] [-timeout duration] [-run regexp] [-skip regexp] [-slow regexp] [-machine i/n] packages")
	}
	wanted, err := picker(*only, *skip)
	if err != nil {
		return err
	}
	slowOnes, err := regexp.Compile(*slow)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "splittest-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	pkgs, err := build(tmp, flag.Args())
	if err != nil {
		return err
	}
	var parts []part
	for _, p := range pkgs {
		list := exec.Command(p.bin, "-test.list", ".")
		list.Dir = p.dir
		out, err := output(list)
		if err != nil {
			return err
		}
		names := slices.DeleteFunc(testNames(out), func(name string) bool { return !wanted(name) })
		if len(names) == 0 {
			return fmt.Errorf("%s has no such tests", p.path)
		}
		if *slow != "" {
			names = first(names, slowOnes)
		}
		machines := split(names, shares)
		if share > len(machines) {
			// Fewer tests than machines.
			continue
		}
		here := split(machines[share-1], *n)
		for i, names := range here {
			parts = append(parts, part{p, i + 1, len(here), names})
		}
	}

	failed := 0
	var mu sync.Mutex
	var all sync.WaitGroup
	for _, p := range parts {
		all.Go(func() {
			cmd := exec.Command(p.bin, "-test.paniconexit0", "-test.timeout", timeout.String(), "-test.run", pattern(p.names))
			cmd.Dir = p.dir
			began := time.Now()
			out, err := cmd.CombinedOutput()
			took := time.Since(began).Seconds()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed++
				fmt.Printf("%s\nFAIL\t%s part %d of %d\t%.3fs\t%v\n", out, p.path, p.i, p.n, took, err)
				return
			}
			fmt.Printf("ok  \t%s part %d of %d, %d tests\t%.3fs\n", p.path, p.i, p.n, len(p.names), took)
		})
	}
	all.Wait()
	if failed > 0 {
		return fmt.Errorf("%d of %d parts failed", failed, len(parts))
	}
	return nil
}

// build builds the packages' test programs into tmp.
func build(tmp string, args []string) ([]pkg, error) {
	out, err := output(exec.Command("go", append([]string{"list", "-f", "{{.ImportPath}}\t{{.Dir}}"}, args...)...))
	if err != nil {
		return nil, err
	}
	var pkgs []pkg
	for line := range strings.Lines(out) {
		path, dir, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			return nil, fmt.Errorf("go list says %q", line)
		}
		// What go test -c calls it. Windows runs only a file named .exe.
		bin := filepath.Join(tmp, filepath.Base(dir)+".test")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		pkgs = append(pkgs, pkg{path, dir, bin})
	}
	_, err = output(exec.Command("go", append([]string{"test", "-c", "-o", tmp + string(filepath.Separator)}, args...)...))
	return pkgs, err
}

// picker reports whether a test is to run: its name matches only, if
// anything, and not skip.
func picker(only, skip string) (func(name string) bool, error) {
	run, err := regexp.Compile(only)
	if err != nil {
		return nil, err
	}
	leave, err := regexp.Compile(skip)
	if err != nil {
		return nil, err
	}
	return func(name string) bool {
		return run.MatchString(name) && (skip == "" || !leave.MatchString(name))
	}, nil
}

// output runs cmd and returns what it printed. An error has what it
// printed as one.
func output(cmd *exec.Cmd) (string, error) {
	var errs bytes.Buffer
	cmd.Stderr = &errs
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w\n%s%s", strings.Join(cmd.Args, " "), err, out, errs.Bytes())
	}
	return string(out), nil
}

// testName is a line of -test.list that names what -test.run runs. The
// list has the benchmarks too.
var testName = regexp.MustCompile(`^(Test|Example|Fuzz)\S*$`)

// testNames are the tests in what -test.list printed.
func testNames(list string) []string {
	var names []string
	for line := range strings.Lines(list) {
		if line = strings.TrimSpace(line); testName.MatchString(line) {
			names = append(names, line)
		}
	}
	return names
}

// split deals names out to at most n parts in turn. Slow tests stand
// together in their file, and the list is in the files' order, so each
// part has some of them.
func split(names []string, n int) [][]string {
	parts := make([][]string, min(n, len(names)))
	for i, name := range names {
		parts[i%len(parts)] = append(parts[i%len(parts)], name)
	}
	return parts
}

// first is names with those that match ahead of the others, each in the
// order they were.
func first(names []string, ahead *regexp.Regexp) []string {
	var front, back []string
	for _, name := range names {
		if ahead.MatchString(name) {
			front = append(front, name)
		} else {
			back = append(back, name)
		}
	}
	return append(front, back...)
}

// pattern is the -test.run that runs names and no others.
func pattern(names []string) string {
	return "^(" + strings.Join(names, "|") + ")$"
}
