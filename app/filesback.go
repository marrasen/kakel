package app

import (
	"context"
	"errors"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/filemanager"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/vfs"
	"github.com/marrasen/kakel/words"
)

// Files that come back. A file manager pane on a kakel of the user's own, whose connection is made again by itself,
// reads its folder again once the files are open. So does one on a server that is connected to again for its tunnels
// (reconnectserver.go). Otherwise nothing is tried, and F5 in the pane connects: kakel connects to a server only when
// the user does, or ticked that it should.

// filesWait reports whether a file manager pane shows files of the machine name, or of one reached through it.
func (a *app) filesWait(name machines.ID) bool {
	for id, fp := range a.fmPanes {
		if !fp.done && a.filesKey(id).Of(name) {
			return true
		}
	}
	return false
}

// refreshFilePanes has the file manager panes on the machine key read their folders again.
func (a *app) refreshFilePanes(key machines.ID) {
	for id, fp := range a.fmPanes {
		if fp.done || fp.w == nil || a.filesKey(id) != key {
			continue
		}
		go fp.w.Deliver(gunim.Envelope{From: gunim.ID(FilePaneViews(id) + "/browser"),
			Intent: filemanager.Command{Name: filemanager.CmdRefresh}})
	}
}

// comesBackByItself reports whether the connection the files of key go over is being made again by itself.
func (a *app) comesBackByItself(key machines.ID) bool {
	if window, _, far := key.Far(); far {
		key = window
	}
	// One to a kakel stays a while once it is connected, for its panes
	r, m := a.rejoins[key], a.machines.Get(key)
	return r != nil && !r.stuck && m.Window == nil && m.Conn == nil
}

// filesDialing reports whether F5 in a file manager pane has name connected to.
func (a *app) filesDialing(name machines.ID) bool {
	for key, fm := range a.fmFiles {
		if fm.dialing && key.Of(name) {
			return true
		}
	}
	return false
}

// steadyFiles is how long files have to have been open for them to be opened again by themselves as they end over a
// connection that stands.
const steadyFiles = 10 * time.Second

// watchFiles has f, the files of key just opened, let go of as they end, and opened again where a file manager pane
// shows them: with the connection they go over still there, as when a server's end of them is killed.
func (a *app) watchFiles(key machines.ID, f vfs.FS) {
	w, ok := f.(interface{ Wait() error })
	if !ok {
		return
	}
	opened := time.Now()
	go func() {
		_ = w.Wait()
		a.later(func() {
			m := a.machines.At(key)
			if a.gone || m.Files != f {
				return
			}
			_ = f.Close()
			m.Files = nil
			a.forgetFar(key)
			a.fmGone(key)
			if fm := a.fmFiles[key]; fm != nil && a.filesWait(key) && !m.LetGo && time.Since(opened) >= steadyFiles {
				a.reopenFiles(key, fm, nil)
			}
		})
	}()
}

// tellFilePanes has the panes that lost the files of name, or of a machine reached through it, say whether they are
// on their way back.
func (a *app) tellFilePanes(name machines.ID) {
	if a.gone {
		return
	}
	for key, fm := range a.fmFiles {
		if key.Of(name) && !fm.live() {
			fm.coming.Store(fm.dialing || fm.opening || a.comesBackByItself(key))
			a.refreshFilePanes(key)
		}
	}
}

// filesBack opens again the files that file manager panes lost as the connection to name dropped, now that it is
// connected to again.
func (a *app) filesBack(name machines.ID) {
	for key, fm := range a.fmFiles {
		if key.Of(name) && !fm.live() && a.filesWait(key) {
			a.reopenFiles(key, fm, nil)
		}
	}
}

// filesSettle is how long files that couldn't be opened again wait to hear whether their connection dropped.
const filesSettle = 500 * time.Millisecond

// reopenFiles opens the files fm of key again, over the connection there is, unless they are being opened. Its panes
// read their folders again once they are open (fmBack), and hear why they could not be. gone,
// unless nil, runs where the connection turns out to have ended, with nothing making it again.
func (a *app) reopenFiles(key machines.ID, fm *fmFS, gone func()) {
	if fm.opening || a.filesOpener(key) == nil {
		return
	}
	fm.opening = true
	failed := func(err error) {
		// Where the connection dropped again, that is heard of a moment before or after
		time.AfterFunc(filesSettle, func() {
			a.later(func() {
				fm.opening = false
				if fm.live() {
					return
				}
				if gone != nil && a.filesOpener(key) == nil && !a.comesBackByItself(key) {
					gone()
					return
				}
				a.tellFilePanes(key)
				if err == nil || a.comesBackByItself(key) || a.filesOpener(key) == nil {
					// Dropped or let go of again meanwhile, which says so itself
					return
				}
				a.failed("Couldn't open the files on "+a.machines.Name(key), words.UpperFirst(err.Error())+".")
			})
		})
	}
	if err := a.withFilesHow(key, func(vfs.FS) { fm.opening = false }, failed, true); err != nil {
		failed(err)
	}
	if fm.opening {
		a.tellFilePanes(key)
	}
}

// refreshAsked brings back the files that file manager w shows, where they are gone, as the user asks it to read its
// folder again: with F5, say. Where their machine isn't connected to, it is connected to, and filesBack opens them.
func (a *app) refreshAsked(w *filemanager.Window) {
	for id, fp := range a.fmPanes {
		if fp.w != w || fp.done {
			continue
		}
		key := a.filesKey(id)
		if fm := a.fmFiles[key]; fm != nil && !fm.live() {
			if a.filesOpener(key) != nil {
				a.reopenFiles(key, fm, func() { a.dialForFiles(w, key, fm) })
			} else {
				a.dialForFiles(w, key, fm)
			}
		}
		return
	}
}

// dialForFiles connects to the machine whose files fm of key go over, asking what signing in needs, and has w say why
// where it can't.
func (a *app) dialForFiles(w *filemanager.Window, key machines.ID, fm *fmFS) {
	to := key
	if window, _, far := key.Far(); far {
		to = window
	}
	if fm.dialing && a.machines.Get(to).Dialing != nil {
		// Asked for already, and on its way
		return
	}
	then := func(err error) {
		fm.dialing = false
		if err == nil {
			return
		}
		a.tellFilePanes(key)
		if errors.Is(err, errDeclined) || errors.Is(err, context.Canceled) {
			return
		}
		w.Notify("Couldn't connect to "+a.machines.Name(to), words.UpperFirst(err.Error())+".", "warning")
	}
	fm.dialing = true
	dial := func() error { return a.dialAgainHow(to, true, then) }
	if a.machines.IsKakel(to) {
		dial = func() error { return a.reachWindow(ConnectWindow{Addr: string(to), ID: to, Only: true}, true, then) }
	} else if _, window, quick := a.machines.Quick(to); quick && window && fm.way.Addr != "" {
		// Not in Machines: only the last connection knew its key and what it goes through
		dial = func() error { return a.reachWindow(fm.way, true, then) }
	}
	if err := dial(); err != nil {
		then(err)
		return
	}
	a.tellFilePanes(key)
}

// asksRefresh reports whether env asks a file manager to read its folder again.
func asksRefresh(env gunim.Envelope) bool {
	c, ok := env.Intent.(filemanager.Command)
	return ok && c.Name == filemanager.CmdRefresh
}
