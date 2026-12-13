package remote

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/pkg/sftp"
)

// AuthBlock is kakel's block in a machine's authorized_keys (#356): the
// keys of the user's network, kept by kakel between two marker lines.
// Every line outside it is the user's, and left exactly as it is.
type AuthBlock struct {
	// Network is the network's ID, so two networks each keep their own
	// block, and Name what it is called, for the marker to say.
	Network, Name string
	// Lines are the authorized_keys lines. None takes the block away.
	Lines []string
}

// begin and end are the block's marker lines.
func (b AuthBlock) begin() string {
	return "# >>> kakel network " + b.Network + ": your kakels' keys for " + oneLineName(b.Name) + ". kakel rewrites this block; add your own lines outside it."
}
func (b AuthBlock) end() string { return "# <<< kakel network " + b.Network }

func oneLineName(s string) string { return strings.Join(strings.Fields(s), " ") }

// WithBlock is old, an authorized_keys file, with b in place of the
// block it had: where it was, or at the end. Its own lines keep their
// line endings; the block's take the file's.
func (b AuthBlock) WithBlock(old []byte) []byte {
	nl := "\n"
	if bytes.Contains(old, []byte("\r\n")) {
		nl = "\r\n"
	}
	var block bytes.Buffer
	if len(b.Lines) > 0 {
		block.WriteString(b.begin() + nl)
		for _, l := range b.Lines {
			block.WriteString(oneLineName(l) + nl)
		}
		block.WriteString(b.end() + nl)
	}
	beginMark, endMark := []byte("# >>> kakel network "+b.Network+":"), []byte(b.end())
	lines := bytes.SplitAfter(old, []byte("\n"))
	var out bytes.Buffer
	placed, inside := false, false
	for _, l := range lines {
		bare := bytes.TrimRight(l, "\r\n")
		switch {
		case inside:
			if bytes.Equal(bare, endMark) {
				inside = false
			}
			continue
		case bytes.HasPrefix(bare, beginMark):
			inside = true
			if !placed {
				out.Write(block.Bytes())
				placed = true
			}
			continue
		}
		out.Write(l)
	}
	if !placed && block.Len() > 0 {
		if out.Len() > 0 && !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
			out.WriteString(nl)
		}
		out.Write(block.Bytes())
	}
	return out.Bytes()
}

// windowsHome is a home folder as Windows OpenSSH's SFTP says it,
// /C:/Users/marcus, with the drive.
var windowsHome = regexp.MustCompile(`^/?([A-Za-z]):`)

// WriteAuthorizedKeys writes b into ~/.ssh/authorized_keys on the
// machine c is connected to, atomically: written beside it, then moved
// over it. On Windows it writes administrators_authorized_keys too,
// which Windows OpenSSH reads in place of the user's own file for an
// administrator; where that can't be written, the note says so. It
// returns the files it changed: none when each held b already.
func WriteAuthorizedKeys(c *sftp.Client, b AuthBlock) (changed []string, note string, err error) {
	home, err := c.Getwd()
	if err != nil {
		return nil, "", fmt.Errorf("find the home folder: %w", err)
	}
	dir := path.Join(home, ".ssh")
	if _, err := c.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := c.Mkdir(dir); err != nil {
			return nil, "", fmt.Errorf("make %s: %w", dir, err)
		}
		_ = c.Chmod(dir, 0o700)
	}
	file := path.Join(dir, "authorized_keys")
	did, err := writeBlock(c, file, b)
	if err != nil {
		return nil, "", err
	}
	if did {
		changed = append(changed, file)
	}
	if m := windowsHome.FindStringSubmatch(home); m != nil {
		admins := "/" + m[1] + ":/ProgramData/ssh/administrators_authorized_keys"
		did, err := writeBlock(c, admins, b)
		switch {
		case err != nil:
			note = "administrators_authorized_keys couldn't be written (" + err.Error() + "): if this account is an administrator, Windows reads only that file, so add the keys there by hand"
		case did:
			changed = append(changed, admins)
		}
	}
	return changed, note, nil
}

// writeBlock puts b into the file at name, and reports whether it
// changed it.
func writeBlock(c *sftp.Client, name string, b AuthBlock) (bool, error) {
	var old []byte
	mode := os.FileMode(0o600)
	if f, err := c.Open(name); err == nil {
		old, err = io.ReadAll(io.LimitReader(f, 1<<20))
		_ = f.Close()
		if err != nil {
			return false, fmt.Errorf("read %s: %w", name, err)
		}
		if fi, err := c.Stat(name); err == nil {
			mode = fi.Mode().Perm()
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("read %s: %w", name, err)
	}
	next := b.WithBlock(old)
	if bytes.Equal(next, old) {
		return false, nil
	}
	tmp := name + ".kakel-new"
	f, err := c.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return false, fmt.Errorf("write %s: %w", tmp, err)
	}
	_, werr := f.Write(next)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = c.Remove(tmp)
		return false, fmt.Errorf("write %s: %w", tmp, err)
	}
	_ = c.Chmod(tmp, mode)
	if err := c.PosixRename(tmp, name); err != nil {
		// A server with no posix-rename: plain rename refuses to
		// replace, so the old file goes first.
		if rerr := c.Rename(tmp, name); rerr != nil {
			if derr := c.Remove(name); derr != nil && !errors.Is(derr, fs.ErrNotExist) {
				_ = c.Remove(tmp)
				return false, fmt.Errorf("replace %s: %w", name, errors.Join(err, derr))
			}
			if rerr := c.Rename(tmp, name); rerr != nil {
				return false, fmt.Errorf("replace %s: %w", name, rerr)
			}
		}
	}
	return true, nil
}
