package app

import (
	"context"
	"fmt"
	"log"
	"strconv"

	"github.com/marrasen/gunim/filemanager"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// The folders of a share joined as a machine, where the share gives some
// of the host's folders and not everything. They open in Files panes on
// the share's machine, sandboxed as a link share's folder is: they are
// another person's files, and nothing of them is handed to this
// computer's programs but by Download.

// sharedFolderFS begins the ID of the file system of a share's folder.
// A Files pane showing it stays where it was opened: it is no machine's
// own file system.
const sharedFolderFS = "kakel-share:"

// machineFolders are the folders the share ms gives of its host's
// machine, by their names at the top of its file session: none where it
// gives everything, or nothing, or this kakel is not in.
func (a *app) machineFolders(ms *machineShare) []serve.SharedFolder {
	w := a.machines.Get(ms.id).Window
	if w == nil || w.Serve.Whole() || w.Serve.Waiting() {
		return nil
	}
	return w.Serve.Shared()
}

// foldersMay is the most that may be done in any of folders.
func foldersMay(folders []serve.SharedFolder) guestconn.FilesMay {
	most := guestconn.FilesNone
	for _, f := range folders {
		if f.May > most && f.May <= guestconn.FilesChange {
			most = f.May
		}
	}
	return most
}

// foldersName is what the card and the Files pane call folders: the
// folder's name, or how many there are.
func foldersName(folders []serve.SharedFolder) string {
	switch len(folders) {
	case 0:
		return ""
	case 1:
		return folders[0].Name
	}
	return strconv.Itoa(len(folders)) + " folders"
}

// openMachineFolderAt opens the folders of the share ms in a Files pane
// on its machine, where at says.
func (a *app) openMachineFolderAt(ms *machineShare, at Placement) error {
	host := a.machineShareHost(ms)
	if a.machineShareStands(ms.id) != JoinedIn {
		return fmt.Errorf("not connected to %s's share now", host)
	}
	folders := a.machineFolders(ms)
	if foldersMay(folders) == guestconn.FilesNone {
		return fmt.Errorf("%s shares no folder", host)
	}
	name := foldersName(folders)
	if ms.folder == nil {
		ms.folder = guestview.NewSharedFolder(sharedFolderFS+ms.key, name)
	}
	a.reachMachineFolder(ms, true)
	ms.lookOnly = foldersMay(folders) != guestconn.FilesChange
	id, err := a.filePaneWith(ms.id, filemanager.Options{
		FS: ms.folder.FS(), Dir: "/", Top: "/", TopName: name, ReadOnly: ms.lookOnly,
		Name: ProgramName, PrefsPath: guestFilesPrefs(), SystemFrame: a.st.SystemTitleBar,
		Sandboxed: true,
		Log:       func(line string) { log.Print(line) },
	}, at)
	if err != nil {
		return err
	}
	if ms.folderPanes == nil {
		ms.folderPanes = map[string]bool{}
	}
	ms.folderPanes[id] = true
	return nil
}

// isMachineFolder reports whether pane id shows the folders of the share
// ms.
func (a *app) isMachineFolder(ms *machineShare, id string) bool {
	return ms.folderPanes[id] && a.fmPanes[id] != nil
}

// reachMachineFolder asks the host of ms for its folders' channel, over
// the connection there is, where they have none over it. One that could
// not be had is asked for again only as the folders the host gives
// change, or where again says, as a Files pane opens: not on every look
// at the host, which would ask, fail and log twice a second.
func (a *app) reachMachineFolder(ms *machineShare, again bool) {
	w := a.machines.Get(ms.id).Window
	if ms.folder == nil || w == nil {
		return
	}
	if !w.Serve.Heard() {
		// Just in, and the host has not said yet which folders it
		// gives: the panes wait to hear, rather than fail at once.
		// One that dropped before it said is gone a moment later.
		ms.folder.Asking()
		return
	}
	if w.Serve.Waiting() {
		// The host's user has yet to let this kakel in: the panes are
		// told so now, not left to wait for it.
		if ms.folderOver != w.Serve {
			ms.folder.Fail(fmt.Errorf("waiting for %s to let you in", a.machineShareHost(ms)))
		}
		return
	}
	folders := a.machineFolders(ms)
	if len(folders) == 0 {
		// Given none now: the panes fail as the jail says no. Any that
		// waited to hear are told so, not left to wait it out.
		if ms.folderOver != w.Serve {
			ms.folder.Fail(fmt.Errorf("%s shares no folder now", a.machineShareHost(ms)))
		}
		return
	}
	seen := foldersSeen(folders)
	if ms.folderOver == w.Serve && (!ms.folderFailed || ms.folderTried == seen && !again) {
		return
	}
	a.letGoMachineFolder(ms)
	ms.folderOver, ms.folderTried = w.Serve, seen
	ms.folder.Asking()
	ctx, stop := context.WithCancel(a.ctx)
	ms.folderStop = stop
	s, f := w.Serve, ms.folder
	go func() {
		c, err := guestconn.FilesOf(ctx, s)
		post(a, func() {
			switch {
			case a.mshares[ms.id] != ms || ms.folderOver != s || ms.folder != f:
				if err == nil {
					_ = c.Close()
				}
			case err != nil:
				ms.folderFailed = true
				f.Fail(err)
				log.Printf("couldn't reach the folders of the share of the kakel %s: %v", a.machineShareHost(ms), err)
			default:
				f.Set(c)
			}
		})
	}()
}

// letGoMachineFolder lets go of the channel of the folders of ms, and
// calls off any asking for one: their Files panes fail until it is
// reached again.
func (a *app) letGoMachineFolder(ms *machineShare) {
	if ms.folderStop != nil {
		ms.folderStop()
		ms.folderStop = nil
	}
	ms.folderOver, ms.folderTried, ms.folderFailed = nil, "", false
	if ms.folder != nil {
		ms.folder.Set(nil)
	}
}

// tendMachineFolder keeps the Files panes of the folders of ms as the
// host says now: reached over the connection there is, and told whether
// they may change anything.
func (a *app) tendMachineFolder(ms *machineShare) {
	if ms.folder == nil {
		return
	}
	for id := range ms.folderPanes {
		if a.fmPanes[id] == nil {
			delete(ms.folderPanes, id)
		}
	}
	if len(ms.folderPanes) == 0 {
		// The last of its Files panes closed: nothing reads over the
		// channel, which opens again with the next.
		a.letGoMachineFolder(ms)
		return
	}
	a.reachMachineFolder(ms, false)
	folders := a.machineFolders(ms)
	if len(folders) == 0 {
		// Let in again, or given nothing more: the panes stay as they
		// were, and the jail says no.
		return
	}
	lookOnly := foldersMay(folders) != guestconn.FilesChange
	if lookOnly == ms.lookOnly {
		return
	}
	ms.lookOnly = lookOnly
	for id := range ms.folderPanes {
		a.fmPanes[id].w.SetReadOnly(lookOnly)
	}
}

// machineFolderRecipe is how pane p, a Files pane of the folders of the
// share ms, is opened again by a layout: from the share, while this
// kakel is in it.
func (a *app) machineFolderRecipe(ms *machineShare, p Pane) (settings.SavedPane, bool) {
	if p.Kind != KindFileManager || !a.isMachineFolder(ms, p.ID) {
		return settings.SavedPane{}, false
	}
	r := settings.SavedPane{Kind: settings.LayoutFiles, Share: ms.key, ShareHost: a.machineShareHost(ms)}
	if p.Named {
		r.Title = p.Title
	}
	return r, true
}
