package app

import (
	"path/filepath"
	"slices"
	"strconv"

	"github.com/marrasen/kakel/jail"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// shareScope is what a share reaches, as the user picks it: whole
// windows, which take in whatever is moved into them, and single panes.
// serve holds a client to panes alone, so the windows are worked out
// into their panes, and worked out again on every change.
type shareScope struct {
	// Windows are kakel's own windows, by their number.
	Windows []int
	// Panes are single panes, by ID, wherever they are.
	Panes []string
	// Type says the client may type and set sizes; without it, it only
	// watches.
	Type bool
	// Folders are folders of this computer, each named as the client
	// sees it at the top of its files, and what it may do there.
	Folders []serve.Folder
}

// shareScopeOf is what a saved share reaches, as its clients are held to
// it, and false for the Everything share, which holds nobody.
//
// Folders on this computer are in, each with what its item says may be
// done there or else the share's. A folder on another machine is left
// out: only this computer's folders can be held to. So is a folder that
// may be neither looked at nor changed, and one whose path is not whole.
func shareScopeOf(sh settings.Share) (shareScope, bool) {
	if sh.ID == settings.EverythingID || sh.What.Everything {
		return shareScope{}, false
	}
	out := shareScope{Type: sh.May.Type}
	for _, it := range sh.What.Items {
		may := sh.May
		if it.May != nil {
			may = *it.May
		}
		switch it.Kind {
		case settings.ItemWindow:
			// One of an earlier run of kakel names no window of this one.
			if n, err := strconv.Atoi(it.ID); err == nil && !it.Gone {
				out.Windows = append(out.Windows, n)
			}
		case settings.ItemPane:
			if it.Live() {
				out.Panes = append(out.Panes, it.ID)
			}
		case settings.ItemFolder:
			files := filesMay(may.Files)
			if it.Machine != "" || files == jail.None || !filepath.IsAbs(it.Path) {
				continue
			}
			out.Folders = append(out.Folders, serve.Folder{Path: filepath.Clean(it.Path), May: files})
		}
	}
	out.Folders = jail.Named(out.Folders)
	return out, true
}

// filesMay is what a share's Files says may be done with a folder.
// Anything it does not know is nothing.
func filesMay(files string) jail.May {
	switch files {
	case settings.FilesLook:
		return jail.Look
	case settings.FilesChange:
		return jail.Change
	}
	return jail.None
}

// servedScope is sc as serve holds a client to it: the panes in its
// windows now, and its single panes still open, of those offered to
// another kakel at all, in the order they are listed.
func (a *app) servedScope(sc shareScope) *serve.Scope {
	out := &serve.Scope{Panes: []string{}, Type: sc.Type, Folders: slices.Clone(sc.Folders)}
	for _, p := range a.st.Panes {
		if servedKind(p.Kind) == "" {
			continue
		}
		in := slices.Contains(sc.Panes, p.ID)
		if !in {
			if n, ok := a.paneWin(p.ID); ok && slices.Contains(sc.Windows, n) {
				in = true
			}
		}
		if in {
			out.Panes = append(out.Panes, p.ID)
		}
	}
	return out
}

// scopeFor is the scope a client that has just signed in is held to, nil
// for none: a client of remote access, or of a share that gives
// everything. It is called from a goroutine of the server's.
//
// A client of a saved share reaches what the share picks. A client of a
// share this kakel does not know reaches nothing: a share it signed in
// to says what it reaches, never a fall back to everything.
func (a *app) scopeFor(c *serve.Client) *serve.Scope {
	if c.Share() == settings.EverythingID {
		// By a link to the Everything share: everything, as remote
		// access is, once the user let it in.
		return nil
	}
	sc, err := onApp(a, func() (*serve.Scope, error) {
		var share shareScope
		ok := false
		if c.Share() != "" && a.shares.server != nil {
			picked, known := a.savedShareScope(c.Share())
			if !known {
				return &serve.Scope{}, nil
			}
			if picked == nil {
				return nil, nil
			}
			share, ok = *picked, true
		} else if a.serving.shareFor != nil {
			share, ok = a.serving.shareFor(c)
		}
		if !ok {
			if c.Share() != "" {
				return &serve.Scope{}, nil
			}
			return nil, nil
		}
		if a.serving.scoped == nil {
			a.serving.scoped = map[*serve.Client]shareScope{}
		}
		a.serving.scoped[c] = share
		return a.servedScope(share), nil
	})
	if err != nil {
		// The window is closing. The client is held to nothing rather
		// than let reach everything.
		return &serve.Scope{}
	}
	return sc
}

// keepScopes works out again the scope of every scoped client, after a
// change: a pane opened in or moved into a shared window is in at once,
// and one closed or moved out is out, its attaches cut off. A saved
// share's pick is read again too, as it may have changed.
func (a *app) keepScopes() {
	for c, share := range a.serving.scoped {
		srv := a.serving.server
		if c.Share() != "" && a.shares.server != nil {
			srv = a.shares.server
			picked, known := a.savedShareScope(c.Share())
			switch {
			case !known:
				share = shareScope{}
			case picked != nil:
				share = *picked
			}
			a.serving.scoped[c] = share
		}
		if srv != nil {
			srv.SetScope(c, a.servedScope(share))
		}
	}
}

// clientFiles writes to the Window Log what scoped client c did in the
// folders of its share. It is called from a goroutine of the server's.
func (a *app) clientFiles(c *serve.Client, e serve.FileEvent) {
	a.serving.mu.Lock()
	fl := a.serving.filesLogs[c]
	if fl == nil {
		fl = newFilesLog()
		fl.setWho(c.Name)
		if a.serving.filesLogs == nil {
			a.serving.filesLogs = map[*serve.Client]*filesLog{}
		}
		a.serving.filesLogs[c] = fl
		if device := deviceOfKey(c.Key()); device != "" && c.Name == netmember.Nameless(device) {
			go func() { fl.setWho(a.nameOnceKnown(a.ctx, device)) }()
		}
	}
	a.serving.mu.Unlock()
	fl.add(e)
}
