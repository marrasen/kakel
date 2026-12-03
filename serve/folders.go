package serve

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/marrasen/kakel/jail"
	"golang.org/x/crypto/ssh"
)

// FileEvent is one thing a scoped client did in a folder of its scope:
// see jail.Event.
type FileEvent = jail.Event

// jailFor is the jail of c's folders, and what c has of it: made as it is
// first asked for, and set to the folders of c's scope now. It is nil for
// a client that has gone.
func (s *Server) jailFor(c *Client) (*jail.Jail, *jail.Party) {
	c.held.filesMu.Lock()
	defer c.held.filesMu.Unlock()
	if c.held.ended {
		return nil, nil
	}
	if c.held.files == nil {
		c.held.files = jail.New(jail.Config{
			OnEvent: func(e jail.Event) {
				if s.cfg.OnFiles != nil {
					s.cfg.OnFiles(c, e)
				}
			},
			Report: s.onError,
		})
		// It may use its folders while its scope has any: not while it
		// waits to be let in, which holds it to nothing.
		c.held.party = jail.NewParty(func() bool {
			sc := c.scopeOf()
			return sc != nil && len(sc.Folders) > 0
		})
		s.setFoldersLocked(c)
	}
	return c.held.files, c.held.party
}

// keepFolders sets c's jail, where it has one, to the folders of its
// scope now: a folder its scope no longer names, or names for less, has
// what was open in it for more closed under the client.
func (s *Server) keepFolders(c *Client) {
	c.held.filesMu.Lock()
	defer c.held.filesMu.Unlock()
	if c.held.files != nil {
		s.setFoldersLocked(c)
	}
}

// setFoldersLocked sets c's jail to the folders of its scope now. The
// scope is read with filesMu held, so whichever change comes last is
// what the jail is left with.
func (s *Server) setFoldersLocked(c *Client) {
	var folders []Folder
	if sc := c.scopeOf(); sc != nil {
		folders = sc.Folders
	}
	if err := c.held.files.Set(folders); err != nil {
		s.onError(fmt.Errorf("serve: share folders with %s: %w", c.Name, err))
	}
}

// endFolders shares no more folders with c, which has gone: what it left
// open is closed, and the part files it left go.
func (s *Server) endFolders(c *Client) {
	c.held.filesMu.Lock()
	defer c.held.filesMu.Unlock()
	c.held.ended = true
	if c.held.files != nil {
		c.held.files.End()
	}
}

// runJail gives a scoped client the folders of its scope, and nothing
// else of this machine, until one end or the other is done.
//
// ctx ends when the client's connection has finished.
func (s *Server) runJail(ctx context.Context, nch ssh.NewChannel, c *Client) {
	j, p := s.jailFor(c)
	if j == nil || !j.Shares() {
		_ = nch.Reject(ssh.Prohibited, notShared)
		return
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		s.onError(fmt.Errorf("serve: take a file session: %w", err))
		return
	}
	go ssh.DiscardRequests(reqs)
	j.Serve(ctx, ch, p)
	if err := ch.Close(); err != nil && !errors.Is(err, io.EOF) {
		s.onError(fmt.Errorf("serve: close a file session: %w", err))
	}
}
