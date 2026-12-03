package guest

import (
	"context"
	"errors"
	"fmt"

	"github.com/marrasen/kakel/jail"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The share's folder, as its guest reaches it: SFTP, on a channel of its
// own, to a jail of the share's that knows nothing but that one folder.
// See package jail for what is refused and how.

// FilesMay is what a guest may do with the share's folder.
type FilesMay = jail.May

const (
	// FilesNone shares no files. The channel is refused, and on one opened
	// before, every request.
	FilesNone = jail.None
	// FilesLook lists folders and reads files.
	FilesLook = jail.Look
	// FilesChange also creates, writes, renames and removes, and sets the
	// times a file has.
	FilesChange = jail.Change
)

// filesAtOnce is how many files channels one connection may have open at
// once.
const filesAtOnce = 2

// mostHandles is how many files and folders one connection may have open
// at once, of all its channels.
const mostHandles = jail.MostHandles

// ErrNoFiles is a host that shares no files, or none now.
var ErrNoFiles = errors.New("no files are shared")

// FileOp is what a guest did in the share's folder.
type FileOp = jail.Op

// What a guest did: see the jail's own.
const (
	FileDownloaded = jail.Downloaded
	FileUploaded   = jail.Uploaded
	FileRenamed    = jail.Renamed
	FileRemoved    = jail.Removed
	FolderCreated  = jail.FolderCreated
	FileChanged    = jail.Changed
	FileTimed      = jail.Timed
	FileWriting    = jail.Writing
)

// FileEvent is one thing a guest did in the share's folder, for the
// Window Log: see jail.Event.
type FileEvent = jail.Event

// IsPartFile reports whether a guest's path names a part file, which
// gunim's file manager writes an upload through before it renames it to
// its own name.
func IsPartFile(p string) bool { return jail.IsPart(p) }

// SetFiles sets the folder a guest reaches, and what it may do there. An
// empty dir, or FilesNone, shares no files. Once it has returned, no
// request is begun that may does not allow, and nothing is begun in the
// folder before: every file that was open for more, or in another folder,
// is closed, and the guest is told so as it uses it. The error is a folder
// that could not be opened, and no files are shared then.
//
// It does not wait for the guest: a request already under way finishes,
// and nothing else does.
func (h *Host) SetFiles(dir string, may FilesMay) error {
	var share []jail.Folder
	if dir != "" && may != FilesNone {
		share = []jail.Folder{{Path: dir, May: may}}
	}
	return h.files.Set(share)
}

// files serves one channel to the folder, until it ends.
func (c *hostConn) files(ch ssh.Channel) {
	defer c.releaseFiles()
	c.h.files.Serve(c.ctx, ch, c.party)
}

// reserveFiles makes room for a channel to the folder.
func (c *hostConn) reserveFiles() error {
	if !c.h.files.Shares() {
		return ErrNoFiles
	}
	h := c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.phase != PhaseIn || h.cur != c:
		return ErrNoFiles
	case c.filing >= filesAtOnce:
		return errors.New("too many files channels are open")
	}
	c.filing++
	return nil
}

func (c *hostConn) releaseFiles() {
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	c.filing--
}

// Files opens the share's folder, as an SFTP client: its top is the
// folder's, and nothing above it is there. What it may do is what the host
// allows as each request comes, and anything else fails, as does a file
// the host closed under it. The error is ErrNoFiles where the host shares
// none, or ErrLost.
//
// The caller closes the client, which leaves the session open.
func (s *Session) Files(ctx context.Context) (*sftp.Client, error) {
	ch, reqs, err := openChannel(ctx, s.conn, s.gone, chanFiles, nil)
	var no *ssh.OpenChannelError
	switch {
	case ctx.Err() != nil && err != nil:
		return nil, ctx.Err()
	case errors.As(err, &no):
		return nil, ErrNoFiles
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrLost, err)
	}
	go ssh.DiscardRequests(reqs)
	// The host answers at once, or the channel ends.
	stop := context.AfterFunc(ctx, func() { _ = ch.Close() })
	defer stop()
	c, err := sftp.NewClientPipe(ch, ch)
	if err != nil {
		_ = ch.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", ErrLost, err)
	}
	return c, nil
}
