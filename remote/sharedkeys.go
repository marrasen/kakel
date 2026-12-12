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
var ErrSharedKeyChanged = errors.New("the host key is not the one your kakels know")

// SharedKeyChanged is a shared machine presenting a key of a type the
// user's kakels know another key of. It is ErrSharedKeyChanged.
type SharedKeyChanged struct {
	Host string
	Key  ssh.PublicKey
	Was  []ssh.PublicKey
}

func (c *SharedKeyChanged) Error() string {
	was := make([]string, 0, len(c.Was))
	for _, k := range c.Was {
		was = append(was, ssh.FingerprintSHA256(k))
	}
	return fmt.Sprintf("the host key for %s has changed: your kakels know its %s key as %s, and it now presents %s. "+
		"Every kakel of yours refuses it. If the server was rebuilt, pick Forget Host Key on All Kakels in its gear menu, and connect again",
		c.Host, c.Key.Type(), strings.Join(was, " or "), ssh.FingerprintSHA256(c.Key))
}

func (c *SharedKeyChanged) Is(target error) bool { return target == ErrSharedKeyChanged }

// sharedCheck checks a host key against the keys the user's kakels keep
// first: one of them is taken as it is, and another key of a type they
// know is refused, with no question. A key of a type they don't know
// goes to local, known_hosts and the question, and is kept for all once
// taken.
func sharedCheck(shared SharedHostKeys, local ssh.HostKeyCallback) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		var was []ssh.PublicKey
		for _, k := range shared.Known(hostname) {
			if bytes.Equal(k.Marshal(), key.Marshal()) {
				return nil
			}
			if k.Type() == key.Type() {
				was = append(was, k)
			}
		}
		if len(was) > 0 {
			return &SharedKeyChanged{Host: hostname, Key: key, Was: was}
		}
		if err := local(hostname, remote, key); err != nil {
			return err
		}
		shared.Learned(hostname, key)
		return nil
	}
}
