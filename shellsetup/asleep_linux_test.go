package shellsetup

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// childrenAsleep reports whether every live child of this process
// sleeps, as a shell does once it waits for a key.
func childrenAsleep() (bool, error) {
	stats, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		return false, err
	}
	me := strconv.Itoa(os.Getpid())
	found := false
	for _, path := range stats {
		raw, err := os.ReadFile(path)
		if err != nil {
			// The process ended after the glob.
			if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
				continue
			}
			return false, err
		}
		// pid (comm) state ppid ..., and comm may hold spaces and ")"
		stat := string(raw)
		fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
		if len(fields) < 2 || fields[1] != me || fields[0] == "Z" {
			continue
		}
		if fields[0] != "S" {
			return false, nil
		}
		found = true
	}
	return found, nil
}
