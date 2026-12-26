// Package keyfile reads SSH key files, and the .pub beside them, the one way
// that can't hang: a regular file alone, as a pipe, a device or a socket may
// never answer, and within a time limit, as a network home may not either. A
// read that doesn't end in time is left to end by itself.
package keyfile

import (
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/crypto/ssh"
)

// Most is the most a key file, or a .pub, may hold: 32 KiB, many times the
// largest key.
const Most = 32 << 10

// Wait is how long a key file, or its .pub, has to be read.
var Wait = 2 * time.Second

var (
	// ErrNotRegular is a path that names something other than a file: a
	// folder, a pipe, a device or a socket.
	ErrNotRegular = errors.New("that isn't a file a key is kept in")
	// ErrSlow is a file that didn't answer within Wait.
	ErrSlow = errors.New("the key file didn't answer in time")
	// ErrTooLarge is a file over Most.
	ErrTooLarge = errors.New("the key file is too large to be a key")
)

// Read reads the regular file at path, of at most Most bytes, within wait.
func Read(path string, wait time.Duration) ([]byte, error) {
	type read struct {
		b   []byte
		err error
	}
	done := make(chan read, 1)
	go func() {
		b, err := readNow(path)
		done <- read{b, err}
	}()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case r := <-done:
		return r.b, r.err
	case <-t.C:
		return nil, ErrSlow
	}
}

// readNow is Read with no time limit.
func readNow(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	// Looked at again once open: what was a file a moment ago may not be.
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	b, err := io.ReadAll(io.LimitReader(f, Most+1))
	if err != nil {
		return nil, err
	}
	if len(b) > Most {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Public is the public key of the key file at path, read without its
// passphrase: from the key where it isn't locked, from the clear header of
// OpenSSH's format, or from the .pub beside it, each read as Read reads. nil
// where none of them says.
func Public(path string) ssh.PublicKey {
	if b, err := Read(path, Wait); err == nil {
		s, err := ssh.ParsePrivateKey(b)
		if err == nil {
			return s.PublicKey()
		}
		if m, ok := errors.AsType[*ssh.PassphraseMissingError](err); ok && m.PublicKey != nil {
			return m.PublicKey
		}
	}
	pk, _, ok := Pub(path)
	if !ok {
		return nil
	}
	return pk
}

// Pub is the public key in the .pub beside the key file at path, and its
// comment, read as Read reads.
func Pub(path string) (ssh.PublicKey, string, bool) {
	b, err := Read(path+".pub", Wait)
	if err != nil {
		return nil, "", false
	}
	pk, comment, _, _, err := ssh.ParseAuthorizedKey(b)
	if err != nil {
		return nil, "", false
	}
	return pk, comment, true
}
