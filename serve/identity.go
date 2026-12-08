// Package serve lets one kakel window take over another's.
//
// A window can listen for a client on a port of its own. What crosses
// the wire is what the host has open and the bytes of whatever the
// client attaches to, never the screen: the two machines have screens
// of different sizes, and often of different shapes, so the client
// draws its own.
//
// Nothing here runs unless the user turns it on. A window that is not
// serving holds no listener, no keys and no port.
package serve

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/newfile"
	"golang.org/x/crypto/ssh"
)

// The files a serving window keeps, in the directory conf gives
// kakel. The host key is private and goes wherever conf.Private says.
const (
	keyFile = "serve_host_key"

	// ownKeyFile is the key this kakel signs in to other kakels with
	// when the user has none of their own: see OwnKeyPath.
	ownKeyFile = "kakel_key"

	// AuthFile lists the keys allowed to take this window over.
	AuthFile = "authorized_keys"
)

// Dir returns the directory a serving window keeps its public files in.
func Dir() (string, error) { return conf.Dir() }

// privateDir returns the directory the host key lives in.
func privateDir() (string, error) { return conf.Private() }

// HostKeyPath returns where the host key lives.
func HostKeyPath() (string, error) {
	at, err := privateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(at, keyFile), nil
}

// AuthorizedKeysPath returns where the keys allowed to connect live.
func AuthorizedKeysPath() (string, error) {
	at, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(at, AuthFile), nil
}

// OwnKeyPath returns where the key this kakel signs in with lives when
// the user has no SSH key: in kakel's private folder, never in ~/.ssh,
// which is the user's own. A share's code lets in any key, so the key is
// only there to sign in with, and to be the same key each time, as
// "Remember them for this share" adds the key the host sees.
func OwnKeyPath() (string, error) {
	at, err := privateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(at, ownKeyFile), nil
}

// OwnKey reads the key at path, OwnKeyPath's, making one the first
// time, as HostKey does the host key.
func OwnKey(path string) (ssh.Signer, error) { return keyAt(path, "kakel's own key") }

// HostKey reads the window's own key, making one the first time.
//
// It is what a client checks this machine by, the way known_hosts
// checks any other server, so it has to be the same key every time the
// window opens. A window that made a fresh one on each start would look
// to its own client exactly like a machine in the middle.
//
// Written before it is used, and a failure to write is a failure to
// serve. A key that only exists in memory would be that fresh key again
// the next time.
func HostKey(path string) (ssh.Signer, error) { return keyAt(path, "the host key") }

// keyAt reads the key at path, making one the first time, called what
// in what it says.
func keyAt(path, what string) (ssh.Signer, error) {
	signer, err := readKey(path, what)
	if err == nil || !(errors.Is(err, os.ErrNotExist) || errors.Is(err, errClaimed)) {
		return signer, err
	}
	signer, err = makeKey(path, what)
	if !errors.Is(err, os.ErrExist) {
		return signer, err
	}
	// Another window made one between the read and the write. Theirs is
	// the one on disk, so theirs is the one this machine is known by --
	// once it has finished writing it, which on a filesystem without
	// hard links is a moment after it claims the name.
	for range 40 {
		signer, err = readKey(path, what)
		if !errors.Is(err, errClaimed) {
			return signer, err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, fmt.Errorf("serve: %s %s is still being written by another kakel", what, path)
}

// errClaimed is a key file with nothing in it yet: another kakel has
// claimed the name and not filled it, or one that did so died.
var errClaimed = errors.New("serve: the key file is not written yet")

// modesMeanSomething is whether a file mode says who can read a file.
//
// Windows has none to read: what keeps the key private there is the
// directory it is in, which belongs to one account. A test sets this to
// pin the check on whichever platform it is running on.
var modesMeanSomething = runtime.GOOS != "windows"

// readKey reads the key from disk, refusing one anybody else can
// read. what is what the key is called in what it says.
func readKey(path, what string) (ssh.Signer, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("serve: read %s %s: %w", what, path, err)
	}
	if newfile.IsClaim(path) {
		return nil, errClaimed
	}
	if modesMeanSomething && info.Mode().Perm()&0o077 != 0 && !modesStick(filepath.Dir(path)) {
		// A stick formatted FAT32 or exFAT, mounted so every file on it
		// is open to others: the mode is the mount's, and it is real --
		// anybody on this machine can read the key. Refused the same, but
		// told what would make it private.
		return nil, fmt.Errorf(
			"serve: %s %s is readable by others (mode %04o), because the"+
				" drive it is on gives every file that mode. Mount it with fmask=0077,"+
				" or keep kakel's files on a drive that keeps file permissions",
			what, path, info.Mode().Perm())
	}
	if modesMeanSomething && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf(
			"serve: %s %s is readable by others (mode %04o)."+
				" Fix its permissions, or delete it and let kakel make another",
			what, path, info.Mode().Perm())
	}
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("serve: read %s %s: %w", what, path, err)
	}
	signer, err := ssh.ParsePrivateKey(pemBytes)
	if err != nil {
		return nil, fmt.Errorf("serve: read %s %s: %w", what, path, err)
	}
	return signer, nil
}

// modesStick reports whether a file made private in a directory stays
// private, which is not so on a filesystem that keeps no modes: FAT32
// and exFAT on Linux and macOS give every file the mode the drive was
// mounted with. That mode is enforced, so a key it opens to others is
// one others can read, and is refused like any other; this is only for
// saying why, and what would fix it.
//
// Asked of a file of its own rather than of the key, so the key's mode
// is never changed behind the user's back.
var modesStick = probeModes

// probeModes is modesStick, asked of the filesystem.
func probeModes(dir string) bool {
	f, err := os.CreateTemp(dir, ".mode-*")
	if err != nil {
		// Nothing to learn from, so the mode is taken at its word.
		return true
	}
	probe := f.Name()
	defer func() { _ = os.Remove(probe) }()
	if err := errors.Join(f.Chmod(0o600), f.Close()); err != nil {
		return true
	}
	info, err := os.Stat(probe)
	return err != nil || info.Mode().Perm()&0o077 == 0
}

// makeKey writes a new key, the host key or kakel's own, and returns
// it. what is what the key is called in what it says.
//
// Written whole to a file of its own and then linked into place, so the
// key either exists complete or does not exist at all. Two kakels
// starting together must not each think they made the key -- they would
// present different ones, which for the host key is the very alarm a
// host key is for, and for kakel's own key is a key a host remembered
// gone -- and the one that loses the link reads what the winner wrote.
// Creating the real file and then filling it would leave the loser
// reading an empty one.
//
// A kakel killed part way leaves the temporary file behind and nothing
// else. The next start makes its own.
func makeKey(path, what string) (ssh.Signer, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("serve: make %s: %w", what, err)
	}
	block, err := ssh.MarshalPrivateKey(key, "kakel")
	if err != nil {
		return nil, fmt.Errorf("serve: encode %s: %w", what, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("serve: make %s: %w", filepath.Dir(path), err)
	}
	// Whole or not at all, and never over a key another window made a
	// moment ago: this machine would answer to two. newfile also works
	// where there are no hard links, which a copy on a USB stick needs.
	if err := newfile.Write(path, pem.EncodeToMemory(block), 0o600); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, err
		}
		return nil, fmt.Errorf("serve: put %s at %s: %w", what, path, err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, fmt.Errorf("serve: use %s: %w", what, err)
	}
	return signer, nil
}

// Fingerprint is how the host key is spelled when it is shown to
// somebody, which is the way ssh and ssh-keygen spell it.
//
// There is nothing else to check a first connection against, so it has
// to read the same here as it does in the tools the user already has.
func Fingerprint(key ssh.PublicKey) string { return ssh.FingerprintSHA256(key) }
