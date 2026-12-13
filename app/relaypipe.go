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
// ~/.ssh/config names it with no secret: a kakel of this kakel's network
// by the name it goes by there, through the network relay, signed in to
// with this kakel's device key; or a kakel saved in Machines as served
// through a relay, by the link saved with it.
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
	if root != "" {
		if m, err := netmember.Find(root); err == nil && m != nil && m.Joined() {
			r, err := m.Roster()
			if err != nil {
				return nil, err
			}
			for id, n := range m.Names() {
				if _, in := r.Device(id); !in || id == m.Info.Device {
					continue
				}
				known = append(known, n)
				if strings.EqualFold(n, want) {
					c, err := m.Client()
					if err != nil {
						return nil, err
					}
					return c.Join(ctx, id)
				}
			}
		}
	}
	if book != "" {
		if b, err := remote.LoadBook(book); err == nil {
			for _, h := range b.Hosts() {
				if !h.Window || h.Code == "" {
					continue
				}
				known = append(known, h.Name)
				if strings.EqualFold(h.Name, want) {
					l, err := relay.ParseLink(h.ServeAddr())
					if err != nil {
						return nil, fmt.Errorf("%s: %w", h.Name, err)
					}
					return relay.Join(ctx, l, d)
				}
			}
		}
	}
	if len(known) == 0 {
		return nil, fmt.Errorf("no kakel is called %q: this kakel is in no network, and has no kakel saved that serves through a relay", want)
	}
	slices.Sort(known)
	return nil, fmt.Errorf("no kakel is called %q; the kakels known here are %s", want, strings.Join(known, ", "))
}
