package app

import (
	"context"
	"errors"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/filemanager"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/vfs"
	"github.com/marrasen/kakel/words"
)

// Files that come back. A file manager pane whose machine's connection drops has it made again by itself, as tunnels
// that connect automatically do (reconnectserver.go), and reads its folder again once the files are open. Where
// nothing is tried, as after Disconnect or a sign-in only the user can answer, F5 in the pane connects.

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
	r := a.rejoins[key]
	return r != nil && !r.stuck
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
			a.reopenFiles(key, fm)
		}
	}
}

// reopenFiles opens the files fm of key again, over the connection there is, unless they are being opened. Its panes
// read their folders again once they are open (fmBack), and hear why they could not be.
func (a *app) reopenFiles(key machines.ID, fm *fmFS) {
	if fm.opening {
		return
	}
	fm.opening = true
	failed := func(err error) {
		fm.opening = false
		a.tellFilePanes(key)
		if err == nil || a.comesBackByItself(key) || a.filesOpener(key) == nil {
			// Dropped or let go of again meanwhile, which says so itself
			return
		}
		a.failed("Couldn't open the files on "+a.machines.Name(key), words.UpperFirst(err.Error())+".")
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
				a.reopenFiles(key, fm)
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
	if err := a.dialAgainHow(to, true, then); err != nil {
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
