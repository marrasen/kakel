// Command splittest runs one package's tests in several processes at
// once, each with its share of them.
//
//	go run ./internal/splittest ./app
//
// It is for a package whose tests wait more than they work, and can't
// run in parallel in one process as they set what the process shares:
// its environment, its clipboard. As with go test, only the output of a
// process that failed is shown.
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

func run() error {
	n := flag.Int("n", 8, "how many processes to run the tests in")
	timeout := flag.Duration("timeout", 10*time.Minute, "how long each process may take")
	flag.Parse()
	if flag.NArg() != 1 || *n < 1 {
		return errors.New("usage: splittest [-n processes] [-timeout duration] package")
	}
	pkg := flag.Arg(0)

	// Tests run in their package's folder.
	out, err := output(exec.Command("go", "list", "-f", "{{.Dir}}", pkg))
	if err != nil {
		return err
	}
	dir := strings.TrimSpace(out)
	tmp, err := os.MkdirTemp("", "splittest-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	// Windows runs only a file named .exe, and the others don't mind.
	bin := filepath.Join(tmp, "split.test.exe")
	if _, err := output(exec.Command("go", "test", "-c", "-o", bin, pkg)); err != nil {
		return err
	}
	list := exec.Command(bin, "-test.list", ".")
	list.Dir = dir
	out, err = output(list)
	if err != nil {
		return err
	}
	names := testNames(out)
	if len(names) == 0 {
		return fmt.Errorf("%s has no tests", pkg)
	}

	parts := split(names, *n)
	failed := 0
	var mu sync.Mutex
	var all sync.WaitGroup
	for i, part := range parts {
		all.Go(func() {
			cmd := exec.Command(bin, "-test.paniconexit0", "-test.timeout", timeout.String(), "-test.run", pattern(part))
			cmd.Dir = dir
			began := time.Now()
			out, err := cmd.CombinedOutput()
			took := time.Since(began).Seconds()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed++
				fmt.Printf("%s\nFAIL\t%s part %d of %d\t%.3fs\t%v\n", out, pkg, i+1, len(parts), took, err)
				return
			}
			fmt.Printf("ok  \t%s part %d of %d, %d tests\t%.3fs\n", pkg, i+1, len(parts), len(part), took)
		})
	}
	all.Wait()
	if failed > 0 {
		return fmt.Errorf("%d of %d parts failed", failed, len(parts))
	}
	return nil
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

// pattern is the -test.run that runs names and no others.
func pattern(names []string) string {
	return "^(" + strings.Join(names, "|") + ")$"
}
