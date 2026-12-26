package remote

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"strings"

	"golang.org/x/crypto/ssh"
)

// SharedHostKeys are the host keys the kakels of the user's network keep
// together for the machines shared with them, so a key learned on one
// kakel is known on all, and a changed key fails on all.
type SharedHostKeys interface {
	// Known are the keys kept for hostname, as the check names it:
	// host:port.
	Known(hostname string) []ssh.PublicKey
	// Learned keeps key for hostname, taken on this kakel by
	// known_hosts or the user's yes, for every kakel of the user's.
	Learned(hostname string, key ssh.PublicKey)
}

// ErrSharedKeyChanged says a shared machine presents another key than
// the one the user's kakels know for it.
var ErrSharedKeyChanged = errors.New("the host key is not the one your computers know")

// SharedKeyChanged is a shared machine presenting a key the user's
// kakels don't know, when they know one for it. Key is nil when it had
// no key of a type they know to present. It is ErrSharedKeyChanged.
type SharedKeyChanged struct {
	Host string
	Key  ssh.PublicKey
	Was  []ssh.PublicKey
	// Fix says what to do about it, "" for Forget Host Key on All
	// Kakels.
	Fix string
}

func (c *SharedKeyChanged) Error() string {
	was := make([]string, 0, len(c.Was))
	for _, k := range c.Was {
		was = append(was, k.Type()+" "+ssh.FingerprintSHA256(k))
	}
	now := "it has no key of those types any more"
	if c.Key != nil {
		now = "it now presents " + c.Key.Type() + " " + ssh.FingerprintSHA256(c.Key)
	}
	fix := c.Fix
	if fix == "" {
		fix = "If the server was rebuilt, pick Forget Host Key on All Kakels in its gear menu, and connect again"
	}
	return fmt.Sprintf("the host key for %s has changed: your computers know it as %s, and %s. "+
		"Every kakel of yours refuses it. %s",
		c.Host, strings.Join(was, " or "), now, fix)
}

// KeyFixer is a SharedHostKeys that says itself what to do when a key
// changed, in place of Forget Host Key on All Kakels.
type KeyFixer interface {
	ChangedFix() string
}

func (c *SharedKeyChanged) Is(target error) bool { return target == ErrSharedKeyChanged }

// sharedCheck checks a host key against the keys the user's kakels keep
// first: one of them is taken as it is, and any other key is refused,
// whatever its type, with no question. Only a host they know no key for
// goes to local, known_hosts and the question, and its key is kept for
// all once taken.
func sharedCheck(shared SharedHostKeys, local ssh.HostKeyCallback) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		was := shared.Known(hostname)
		for _, k := range was {
			if bytes.Equal(k.Marshal(), key.Marshal()) {
				return nil
			}
		}
		if len(was) > 0 {
			changed := &SharedKeyChanged{Host: hostname, Key: key, Was: was}
			if f, ok := shared.(KeyFixer); ok {
				changed.Fix = f.ChangedFix()
			}
			return changed
		}
		if err := local(hostname, remote, key); err != nil {
			return err
		}
		shared.Learned(hostname, key)
		return nil
	}
}
