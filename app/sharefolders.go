package app

import (
	"context"
	"errors"
	"log"
	"path/filepath"

	"github.com/marrasen/gunim/driver"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/settings"
)

// chooseShareFolder asks the user for a folder to add to a share, in the
// system's dialog, on a goroutine of its own, and adds it once chosen.
func (a *app) chooseShareFolder(in ChooseShareFolder) error {
	if a.settings == nil {
		return errNoSettings
	}
	sh, ok := a.settings.Share(in.ID)
	if !ok {
		return errors.New("that share is gone")
	}
	if in.ID == settings.EverythingID || sh.ForAgent() {
		// Remote access gives every folder, and the agent none.
		return errors.New("this share takes no folders")
	}
	w := a.winByID(in.Window)
	if w == nil || w.gone {
		return errors.New("the window is closed")
	}
	start := a.folderShown(in.Window)
	c := w.c
	go func() {
		chosen, err := c.ChooseFiles(a.ctx, driver.ChooseOptions{Title: "Choose a Folder to Share", Folders: true, Folder: start})
		post(a, func() {
			switch {
			case errors.Is(err, driver.ErrNoChooser):
				a.failed("Couldn't choose a folder", "This system has no folder dialog.")
			case err != nil && !errors.Is(err, context.Canceled):
				log.Printf("couldn't choose a folder to share: %v", err)
				a.failed("Couldn't choose a folder", reason(err))
			case len(chosen) > 0:
				if err := a.addShareFolder(in.ID, chosen[0]); err != nil {
					log.Printf("couldn't add the folder %s to a share: %v", chosen[0], err)
					a.failed("Couldn't add the folder", reason(err))
				}
			}
		})
	}()
	return nil
}

// addShareFolder adds folder dir of this computer to the share id, to
// look at. One it gives already stays as it is.
func (a *app) addShareFolder(id, dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("kakel needs the whole path of the folder")
	}
	dir = filepath.Clean(dir)
	return a.editShare(id, func(sh *settings.Share) {
		for _, it := range sh.What.Items {
			if it.Kind == settings.ItemFolder && it.Machine == "" && samePath(it.Path, dir) {
				return
			}
		}
		sh.What.Items = append(sh.What.Items, settings.ShareItem{Kind: settings.ItemFolder, Path: dir,
			May: &settings.ShareMay{Files: settings.FilesLook}})
	})
}

// folderShown is the folder the folder dialog for window win starts in:
// the one a Files pane in it shows on this computer, the one with the
// keyboard first, or "" for none.
func (a *app) folderShown(win int) string {
	w := a.winByID(win)
	if w == nil || w.gone {
		return ""
	}
	focus := a.focusIn(w)
	best := ""
	for _, p := range a.panesIn(w) {
		if p.Kind != KindFileManager || p.Machine != machines.Local || p.On != "" {
			continue
		}
		dir := a.filesFolder(p.ID, machines.Local)
		if dir == "" {
			continue
		}
		if p.ID == focus {
			return dir
		}
		if best == "" {
			best = dir
		}
	}
	return best
}
