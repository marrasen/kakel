package view

import (
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/guestconn"
)

// The files of a shared window, as its dialog and its cards offer them:
// what the guest may do with them, and the folder they are in.

// filesMays are what a guest may do with the files, as a choice offers
// them, in the order of guestconn.FilesMay.
var filesMays = []string{"None", "Look", "Change"}

// linkFiles is the choice of what a guest may do with the files, and the
// folder, which fades from one to the next, with Choose… beside it.
type linkFiles struct {
	may    *widget.Segmented
	folder *widget.Pages
	choose *widget.Button
	// path is the folder shown, "" for none.
	path string
	// row is the folder with Choose….
	row *widget.Flex
	// mayFold, on the Sharing pane's page, holds the choice of what may
	// be done in the folder, there once a folder is chosen.
	mayFold *widget.Fold
}

// newLinkFiles is the choice, with may and folder chosen. choose is what
// Choose… sends.
func newLinkFiles(may guestconn.FilesMay, folder string, choose gunim.Intent) *linkFiles {
	f := &linkFiles{may: widget.NewSegmented(filesMays...), folder: widget.NewPages(folderLabel("")), choose: widget.NewButton("Choose…")}
	f.may.Tooltip = "Files"
	f.choose.Tooltip = "Choose the folder to share"
	f.choose.OnClick = widget.Sends(choose)
	f.row = widget.Row(f.folder, f.choose).Grow(f.folder, 1)
	f.row.Cross, f.row.Gap = widget.CrossCenter, linkCardGap
	f.show(may, folder, nil)
	return f
}

// pageRow is the folder as the Sharing pane's page shows it: Folder,
// the folder chosen under it, and Choose… at the end of the row.
func (f *linkFiles) pageRow() gunim.Node {
	text := widget.Column(widget.NewLabel("Folder"), f.folder)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	r := widget.NewLabelled(text, f.choose)
	r.Gap = settingsControl
	f.mayFold = widget.NewFold(under(settingRow("Files in it", "", f.may), spPicks), f.path != "")
	return folded(r, f.mayFold)
}

// folderLabel is a folder as it is shown: its path, which is this
// computer's own, or None.
func folderLabel(path string) *widget.Label {
	if path == "" {
		return faintLabel("None")
	}
	l := selectable(path)
	l.MaxLines = 1
	return l
}

// show shows may and folder, with no files for no folder.
func (f *linkFiles) show(may guestconn.FilesMay, folder string, u *gunim.UI) {
	if folder != f.path {
		f.path = folder
		f.folder.Show(folderLabel(folder), geom.Point{}, u)
	}
	if folder == "" {
		may = guestconn.FilesNone
	}
	if i := int(may); f.may.Selected() != i {
		f.may.SetSelected(i, u)
	}
	f.may.Disabled = folder == ""
	if f.mayFold != nil {
		f.mayFold.SetOpen(folder != "", u)
	}
}

// chosen is what the guest may do, as chosen.
func (f *linkFiles) chosen() guestconn.FilesMay {
	if f.path == "" {
		return guestconn.FilesNone
	}
	return guestconn.FilesMay(f.may.Selected())
}

// focusables are the parts Tab moves through.
func (f *linkFiles) focusables() []gunim.Node {
	if f.may.Disabled {
		return []gunim.Node{f.choose}
	}
	return []gunim.Node{f.may, f.choose}
}
