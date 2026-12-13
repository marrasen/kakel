//go:build !windows

package agentsock

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// sockName is the socket's name in kakel's private folder.
const sockName = "agent.sock"

// longestPath is the longest path a Unix socket may have, with room to
// spare: 108 bytes on Linux, 104 on macOS, the end byte included.
const longestPath = 100

// Path is where the socket of the kakel keeping its private files in
// private listens: private/agent.sock, or, where that is too long for a
// socket, a folder of its own in the system's temporary folder, named
// for private so two kakels on one computer never share it.
func Path(private string) string {
	p := filepath.Join(private, sockName)
	if len(p) <= longestPath {
		return p
	}
	sum := sha256.Sum256([]byte(private))
	return filepath.Join(os.TempDir(), "kakel-"+strconv.Itoa(os.Getuid())+"-"+hex.EncodeToString(sum[:6]), sockName)
}

// tagged is the socket path p with tag in its name: beside it, or,
// where that is too long for a socket, in a folder of its own in the
// system's temporary folder, named for p's folder.
func tagged(p, tag string) string {
	q := strings.TrimSuffix(p, ".sock") + "-" + tag + ".sock"
	if len(q) <= longestPath {
		return q
	}
	sum := sha256.Sum256([]byte(filepath.Dir(p)))
	return filepath.Join(os.TempDir(), "kakel-"+strconv.Itoa(os.Getuid())+"-"+hex.EncodeToString(sum[:6]), "agent-"+tag+".sock")
}

// Listen listens at path, readable by this user only. A socket left
// there by a kakel that ended is taken over; one another kakel still
// answers on is not.
func Listen(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the folder for the agent socket: %w", err)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("the folder for the agent socket %s is not a folder", dir)
	} else if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return nil, fmt.Errorf("the folder for the agent socket %s belongs to another user (uid %d), so kakel won't listen there: "+
			"another user could reach your agent through it. Delete that folder, or ask whoever owns it to", dir, st.Uid)
	} else if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, fmt.Errorf("keep the folder for the agent socket private: %w", err)
		}
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s is in the way of the agent socket, and is not one", path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = c.Close()
			return nil, fmt.Errorf("another kakel already listens at %s", path)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("take over the agent socket left at %s: %w", path, err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen for the agent at %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("keep the agent socket private: %w", err)
	}
	return ln, nil
}

// HasOwn reports whether this computer has an SSH agent of its own for
// the shells kakel starts: SSH_AUTH_SOCK is set.
func HasOwn() bool { return os.Getenv("SSH_AUTH_SOCK") != "" }
