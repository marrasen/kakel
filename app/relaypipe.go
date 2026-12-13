package app

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
)

// PipeByName reaches the kakel called name for kakel -relay-pipe, so
// ~/.ssh/config names it with no secret. It looks as Machines does: a
// machine saved in Machines first, by the link saved with it, which
// must serve through a relay; a kakel of this kakel's network by its
// name last, through the network relay, signed in to with this kakel's
// device key. A kakel picks its own name, so it never stands in for a
// saved machine, and a name two kakels share is refused. A kakel of the
// network is reached through the relay only, never directly at home;
// -proxy is used for both.
func PipeByName(ctx context.Context, name string, d relay.Dialer) (net.Conn, error) {
	root, err := conf.Private()
	if err != nil {
		root = ""
	}
	book, err := remote.BookPath()
	if err != nil {
		book = ""
	}
	return pipeByName(ctx, root, book, name, d)
}

// pipeByName is PipeByName with the networks kept under root and the
// saved machines at book, each skipped where it is "".
func pipeByName(ctx context.Context, root, book, name string, d relay.Dialer) (net.Conn, error) {
	want := strings.TrimSpace(name)
	var known []string
	if book != "" {
		if b, err := remote.LoadBook(book); err == nil {
			if h, ok := b.Lookup(want); ok {
				if !h.Window || h.Code == "" {
					return nil, fmt.Errorf("%s is saved in Machines, but not as a kakel sharing through a relay, so there is no relay to go through", h.Name)
				}
				l, err := relay.ParseLink(h.ServeAddr())
				if err != nil {
					return nil, fmt.Errorf("%s: %w", h.Name, err)
				}
				return relay.Join(ctx, l, d)
			}
			for _, h := range b.Hosts() {
				if h.Window && h.Code != "" {
					known = append(known, h.Name)
				}
			}
		}
	}
	if root != "" {
		if m, err := netmember.Find(root); err == nil && m != nil && m.Joined() {
			r, err := m.Roster()
			if err != nil {
				return nil, err
			}
			var found []string
			for id, n := range m.Names() {
				if _, in := r.Device(id); !in || id == m.Info.Device {
					continue
				}
				known = append(known, n)
				if strings.EqualFold(n, want) {
					found = append(found, id)
				}
			}
			switch len(found) {
			case 0:
			case 1:
				c, err := m.Client()
				if err != nil {
					return nil, err
				}
				c.Proxy = d.Proxy
				return c.Join(ctx, found[0])
			default:
				slices.Sort(found)
				which := make([]string, len(found))
				for i, id := range found {
					dev, _ := r.Device(id)
					which[i] = "a " + roleWords(dev.Role) + " with device ID " + id
				}
				return nil, fmt.Errorf("%d kakels of your network are called %q, so the name doesn't say which: %s",
					len(found), want, strings.Join(which, "; "))
			}
		}
	}
	if len(known) == 0 {
		return nil, fmt.Errorf("no kakel is called %q: this kakel is in no network, and has no kakel saved that serves through a relay", want)
	}
	slices.Sort(known)
	known = slices.Compact(known)
	return nil, fmt.Errorf("no kakel is called %q; the kakels known here are %s", want, strings.Join(known, ", "))
}
