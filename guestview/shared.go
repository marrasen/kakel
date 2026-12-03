package guestview

import (
	"github.com/marrasen/gunim/filemanager"
	"github.com/pkg/sftp"

	"github.com/marrasen/kakel/guestconn"
)

// What kakel's own window for a share it joined has of the page: the
// words for how a share ends, and the share's folder as a file manager
// reads it. kakel shows a share it joined in its Machines pane, with
// ordinary panes, and says what the page says.

// Ending is what the page says of err, an error there is no coming back
// from by trying again, and false for any other. host is who shares, and
// joined says the guest has been in.
func Ending(err error, host string, joined bool) (Over, bool) { return ending(err, host, joined) }

// Trouble says why the host was not reached, in a few words.
func Trouble(err error) string { return troubleOf(err) }

// Ended is what the page says of a share the host ended for why.
func Ended(why guestconn.Reason, host string) Over { return overOf(why, host) }

// Unreached is a host that could not be reached for too long.
func Unreached() Over { return overUnreached }

// Cancelled is a wait for the host that the guest called off.
func Cancelled() Over { return overCancelled }

// SharedFolder is a share's folder as kakel's file manager reads it. Its
// channel is the connection's: Set hands over each one as it is made,
// Asking says one is being asked for, and Fail why none could be had.
// Between them every call fails, as a server's do.
type SharedFolder struct{ fs *sharedFS }

// NewSharedFolder is the folder called name, as the file system of ID id.
func NewSharedFolder(id, name string) *SharedFolder {
	return &SharedFolder{fs: newSharedFS(id, name)}
}

// FS is the folder as the file manager reads it.
func (f *SharedFolder) FS() filemanager.FS { return f.fs }

// Asking says the channel is being asked for: calls wait for it.
func (f *SharedFolder) Asking() { f.fs.asking() }

// Fail says the channel could not be had, and why.
func (f *SharedFolder) Fail(err error) { f.fs.fail(err) }

// Set hands over the folder's channel, or none, closing the one before.
func (f *SharedFolder) Set(c *sftp.Client) { f.fs.set(c) }
